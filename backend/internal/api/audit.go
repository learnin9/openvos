package api

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/audit"
	"openvos/internal/auth"
	"openvos/internal/validation"
)

const auditKey = "operationAudit"

func auditEntry(c *gin.Context) *audit.Entry {
	entry, _ := c.Get(auditKey)
	result, _ := entry.(*audit.Entry)
	return result
}

func auditText(value string, limit int) string {
	var text strings.Builder
	count := 0
	for _, r := range strings.TrimSpace(value) {
		if count == limit {
			break
		}
		if !unicode.IsControl(r) && !unicode.In(r, unicode.Cf) {
			text.WriteRune(r)
			count++
		}
	}
	return text.String()
}

func auditOperation(c *gin.Context) (entry audit.Entry) {
	path := c.FullPath()
	entry.Operator = auth.Username
	entry.Resource, _, _ = strings.Cut(strings.TrimPrefix(path, "/api/"), "/")
	if id, err := strconv.ParseUint(c.Param("id"), 10, 64); err == nil {
		entry.TargetID = id
	}
	switch c.Request.Method {
	case http.MethodPost:
		entry.Action = "create"
	case http.MethodPut, http.MethodPatch:
		entry.Action = "update"
	case http.MethodDelete:
		entry.Action = "delete"
	case http.MethodGet:
		if path == "/api/recharges" {
			entry.Action = "query"
		}
	}
	switch path {
	case "/api/auth/login":
		entry.Action, entry.Operator = "login", ""
	case "/api/auth/password":
		entry.Action, entry.Detail = "update", "修改管理员密码"
	case "/api/preview", "/api/preview/dial", "/api/quote":
		entry.Action = ""
	case "/api/reports/rebuild":
		entry.Action, entry.Detail = "rebuild", "申请重建呼叫报表"
	case "/api/accounts/:id/credit-limit", "/api/carrierAccounts/:id/credit-limit":
		entry.Detail = "调整欠费额度"
	case "/api/accounts/:id/monthly-minimum":
		entry.Detail = "调整月最低消费"
	case "/api/trunks/:id/carrier-account":
		entry.Detail = "绑定或解除结算账户"
	case "/api/:resource/:id":
		entry.Resource = c.Param("resource")
		if resources[entry.Resource] == "" {
			entry.Action = ""
		}
	case "/api/recharges":
		if entry.Action == "create" {
			entry.Detail = "人工充值"
		}
	case "/api/system/smtp":
		entry.Detail = "保存 SMTP 配置"
	case "/api/system/smtp/test":
		entry.Action, entry.Detail = "test", "试发 SMTP 邮件"
	case "/api/system/wecom":
		entry.Detail = "保存企业微信配置"
	case "/api/system/log-settings":
		entry.Detail = "调整系统日志保留天数"
	case "/api/system/sngrep":
		entry.Detail = "调整实时信令跟踪开关"
	case "/api/system/sngrep/:kind/:id":
		entry.Action, entry.Detail = "query", "打开实时信令终端"
	case "/api/system/opensips-config/test":
		entry.Action, entry.Detail = "test", "测试 OpenSIPS 节点配置"
	case "/api/system/opensips-config/restart":
		entry.Action, entry.Detail = "restart", "应用节点配置并重启 OpenSIPS"
	case "/api/system/opensips-memory":
		entry.Detail = "保存 OpenSIPS 启动内存"
	case "/api/system/rtpengine-config/test":
		entry.Action, entry.Detail = "test", "测试 RTPengine 配置"
	case "/api/system/rtpengine-config/restart":
		entry.Action, entry.Detail = "restart", "应用配置并重启 RTPengine"
	case "/api/calls/exports":
		if entry.Action == "create" {
			entry.Action = "export"
		}
	}
	entry.IP = clientIP(c)
	return entry
}

func (s server) auditRequest(c *gin.Context) {
	entry := auditOperation(c)
	if entry.Action == "" {
		return
	}
	entry.CreatedAt = time.Now().UTC()
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	if err := s.db.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true}).Create(&entry).Error; err != nil {
		s.log.Error("操作日志登记失败", zap.String("resource", entry.Resource), zap.String("action", entry.Action), zap.String("ip", entry.IP))
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "操作日志暂时不可用，请稍后重试"})
		return
	}
	c.Set(auditKey, &entry)
}

func (s server) auditResult(c *gin.Context) {
	entry := auditEntry(c)
	if entry == nil || entry.ID == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 3*time.Second)
	defer cancel()
	// WebSocket 升级后 HTTP 状态不再反映终端会话的处理结果。
	if entry.Status == 0 {
		entry.Status = c.Writer.Status()
	}
	if err := s.db.WithContext(ctx).Session(&gorm.Session{SkipDefaultTransaction: true}).
		Model(entry).Select("Operator", "TargetID", "Detail", "Status").Updates(entry).Error; err != nil {
		s.log.Error("操作日志结果写入失败", zap.Uint64("id", entry.ID), zap.String("resource", entry.Resource),
			zap.String("action", entry.Action), zap.String("operator", entry.Operator), zap.String("ip", entry.IP),
			zap.Uint64("target_id", entry.TargetID), zap.Int("status", entry.Status))
	}
}

func (s server) listAudit(c *gin.Context) {
	db := s.db.WithContext(c.Request.Context())
	query := db.Model(&audit.Entry{})
	if resource := c.Query("resource"); resource != "" {
		query = query.Where("resource = ?", resource)
	}
	if action := c.Query("action"); action != "" {
		query = query.Where("action = ?", action)
	}
	if value := strings.TrimSpace(c.Query("ip")); value != "" {
		ip, err := netip.ParseAddr(value)
		if err != nil || ip.Zone() != "" {
			c.JSON(400, gin.H{"error": "请输入完整的 IPv4 或 IPv6 地址"})
			return
		}
		query = query.Where("ip = ?", ip.Unmap().String())
	}
	switch c.Query("result") {
	case "":
	case "success":
		query = query.Where("status >= ? AND status < ?", 200, 300)
	case "failure":
		query = query.Where("status >= ?", 400)
	case "pending":
		query = query.Where("status = ?", 0)
	default:
		c.JSON(400, gin.H{"error": "日志结果参数错误"})
		return
	}
	today := audit.Day(time.Now())
	from, through, err := auditDates(c.Query("startDate"), c.Query("endDate"), today)
	if err != nil {
		s.failure(c, err)
		return
	}
	if from.Before(today) {
		settings, err := audit.ReadSettings(db)
		if err != nil {
			s.failure(c, err)
			return
		}
		cutoff := settings.Cutoff(today)
		if from.Before(cutoff) {
			from = cutoff
		}
	}
	query = query.Where("created_at >= ? AND created_at < ?", from.UTC(), through.AddDate(0, 0, 1).UTC())
	page, err := historyRows[audit.Entry](query, c)
	if err == nil {
		err = resolveAuditAccounts(db, page.Rows)
	}
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

func auditDates(start, end string, today time.Time) (time.Time, time.Time, error) {
	if start == "" && end == "" {
		return today, today, nil
	}
	from, startErr := time.ParseInLocation(time.DateOnly, start, audit.TimeZone)
	through, endErr := time.ParseInLocation(time.DateOnly, end, audit.TimeZone)
	if startErr != nil || endErr != nil || from.UTC().Year() < 1000 || through.Before(from) || through.After(today) {
		return time.Time{}, time.Time{}, validation.Error("请选择有效的开始与结束日期，结束日期最晚为北京时间今天")
	}
	return from, through, nil
}

func (s server) logSettings(c *gin.Context) {
	settings, err := audit.ReadSettings(s.db.WithContext(c.Request.Context()))
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusOK, settings)
}

func (s server) saveLogSettings(c *gin.Context) {
	var input struct {
		RetentionDays int `json:"retentionDays"`
	}
	if !decode(c, &input) {
		return
	}
	if err := audit.SaveRetention(s.db.WithContext(c.Request.Context()), input.RetentionDays); err != nil {
		s.failure(c, err)
		return
	}
	if entry := auditEntry(c); entry != nil {
		entry.Detail = fmt.Sprintf("系统日志保留天数设为 %d 天", input.RetentionDays)
	}
	c.Status(http.StatusNoContent)
}

// 旧日志把查询条件中的账户写在详情开头，展示时仍能解析出账户。
func auditAccountDetail(detail string) (id uint64, remainder string) {
	first, remainder, _ := strings.Cut(detail, "，")
	if value, ok := strings.CutPrefix(first, "账户 #"); ok {
		if id, err := strconv.ParseUint(value, 10, 64); err == nil && id != 0 {
			return id, remainder
		}
	}
	return 0, detail
}

func resolveAuditAccounts(db *gorm.DB, rows []audit.Entry) error {
	type label struct {
		ID   uint64
		Code string
		Name string
	}
	var accountIDs, rechargeIDs []uint64
	for _, row := range rows {
		switch row.Resource {
		case "accounts":
			if row.TargetID != 0 {
				accountIDs = append(accountIDs, row.TargetID)
			}
		case "recharges":
			if row.Action == "create" && row.TargetID != 0 {
				rechargeIDs = append(rechargeIDs, row.TargetID)
			} else if id, _ := auditAccountDetail(row.Detail); id != 0 {
				accountIDs = append(accountIDs, id)
			}
		}
	}
	accounts, recharges := map[uint64]label{}, map[uint64]label{}
	if len(accountIDs) != 0 {
		var found []label
		if err := db.Model(&account.Account{}).Select("id", "code", "name").Where("id IN ?", accountIDs).Scan(&found).Error; err != nil {
			return err
		}
		for _, target := range found {
			accounts[target.ID] = target
		}
	}
	if len(rechargeIDs) != 0 {
		var found []label
		if err := db.Table("recharges AS r").Select(`r.id, r.account_code AS code,
			CASE WHEN r.carrier_account_id<>0 THEN r.carrier_name ELSE COALESCE(a.name, '') END AS name`).
			Joins("LEFT JOIN accounts AS a ON a.id = r.account_id").Where("r.id IN ?", rechargeIDs).Scan(&found).Error; err != nil {
			return err
		}
		for _, target := range found {
			recharges[target.ID] = target
		}
	}
	for i := range rows {
		row := &rows[i]
		var target label
		switch row.Resource {
		case "accounts":
			target = accounts[row.TargetID]
		case "recharges":
			id, remainder := auditAccountDetail(row.Detail)
			if row.Action == "create" && row.TargetID != 0 {
				target = recharges[row.TargetID]
			} else {
				target = accounts[id]
			}
			if target.Code != "" {
				row.Detail = remainder
			}
		}
		if target.Code != "" {
			row.TargetLabel = target.Code
			if target.Name != "" {
				row.TargetLabel += " · " + target.Name
			}
		}
	}
	return nil
}
