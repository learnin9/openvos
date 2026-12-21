package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

type DebtNotice struct {
	CallRecordID     uint64     `gorm:"primaryKey;autoIncrement:false"`
	AccountCode      string     `gorm:"size:64;not null"`
	Balance          int64      `gorm:"not null"`
	CarrierAccount   string     `gorm:"size:132;not null;default:''"`
	CarrierBalance   int64      `gorm:"not null;default:0"`
	CarrierThreshold int64      `gorm:"not null;default:0"`
	CreatedAt        time.Time  `gorm:"not null"`
	NextAttempt      time.Time  `gorm:"not null;index"`
	Attempts         uint8      `gorm:"not null"`
	DeliveredAt      *time.Time `gorm:"index"`
}

// 同一话单同时触发两侧告警时合并入队，事务提交后再异步发送。
func QueueDebt(tx *gorm.DB, job DebtNotice) error {
	return tx.Exec(`INSERT INTO debt_notices (call_record_id, account_code, balance, carrier_account, carrier_balance,
		carrier_threshold, created_at, next_attempt, attempts)
		SELECT ?, ?, ?, ?, ?, ?, ?, ?, 0 FROM settings WHERE id=1 AND wecom_enabled=1`,
		job.CallRecordID, job.AccountCode, job.Balance, job.CarrierAccount, job.CarrierBalance, job.CarrierThreshold,
		job.CreatedAt, job.NextAttempt).Error
}

const maxAttempts = 5

func (s Store) RunDebtNotices(ctx context.Context, db *gorm.DB, log *zap.Logger) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.deliverNext(ctx, db, client); err != nil && ctx.Err() == nil {
				log.Warn("企业微信欠费通知处理失败", zap.Error(err))
			}
		}
	}
}

func (s Store) deliverNext(ctx context.Context, db *gorm.DB, client *http.Client) error {
	db = db.WithContext(ctx)
	saved, err := Read(db)
	if err != nil || !saved.WeComEnabled {
		return err
	}
	now := time.Now().UTC()
	var job DebtNotice
	err = db.Where("delivered_at IS NULL AND attempts < ? AND next_attempt <= ?", maxAttempts, now).
		Order("next_attempt, call_record_id").Take(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	claim := db.Model(&job).Where("attempts=? AND delivered_at IS NULL", job.Attempts).
		Updates(map[string]any{"attempts": job.Attempts + 1, "next_attempt": now.Add(time.Duration(1<<job.Attempts) * time.Minute)})
	if claim.Error != nil || claim.RowsAffected != 1 {
		return claim.Error
	}
	key, err := s.open("wecom-key", saved.WeComKey)
	if err != nil || key == "" {
		return errors.New("读取机器人密钥失败，请检查通知密钥文件")
	}
	if err := sendDebtNotice(ctx, client, key, job); err != nil {
		return err
	}
	return db.Model(&job).Update("delivered_at", time.Now().UTC()).Error
}

func noticeAmount(micro int64) string {
	if micro < 0 {
		return fmt.Sprintf("-%d.%06d", -(micro / 1_000_000), -(micro % 1_000_000))
	}
	return fmt.Sprintf("%d.%06d", micro/1_000_000, micro%1_000_000)
}

func sendDebtNotice(ctx context.Context, client *http.Client, key string, job DebtNotice) error {
	message := "OpenVOS 余额告警"
	if job.AccountCode != "" {
		message = fmt.Sprintf("OpenVOS 欠费通知\n客户账户 %s\n入账后余额 %s 元", job.AccountCode, noticeAmount(job.Balance))
	}
	if job.CarrierAccount != "" {
		message += fmt.Sprintf("\n运营商结算账户 %s\n扣费后余额 %s 元，低于告警阈值 %s 元",
			job.CarrierAccount, noticeAmount(job.CarrierBalance), noticeAmount(job.CarrierThreshold))
	}
	message += fmt.Sprintf("\n话单编号 %d", job.CallRecordID)
	body, err := json.Marshal(map[string]any{"msgtype": "text", "text": map[string]string{"content": message}})
	if err != nil {
		return err
	}
	address := "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=" + url.QueryEscape(key)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return errors.New("无法创建机器人请求")
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return errors.New("无法连接企业微信机器人")
	}
	defer response.Body.Close()
	var result struct {
		Code *int `json:"errcode"`
	}
	if response.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&result) != nil ||
		result.Code == nil || *result.Code != 0 {
		return errors.New("企业微信机器人未接受欠费消息")
	}
	return nil
}
