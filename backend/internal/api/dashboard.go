package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/billing"
	"openvos/internal/report"
	"openvos/internal/telephony"
)

type customerVolume struct {
	Code  string `json:"code"`
	Name  string `json:"name"`
	Calls int64  `json:"calls"`
}

type lossTrunk struct {
	Carrier string `json:"carrier"`
	Profit  string `json:"profit"`
	Total   int64  `json:"total"`
}

type dashboardData struct {
	Day           string           `json:"day"`
	ObservedAt    time.Time        `json:"observedAt"`
	Status        report.Status    `json:"status"`
	PreviousReady bool             `json:"previousReady"`
	Hours         []statisticsRow  `json:"hours"`
	Outbound      []statisticsRow  `json:"outbound"`
	Customers     []customerVolume `json:"customers"`
	Failures      []statisticsRow  `json:"failures"`
	Losses        []lossTrunk      `json:"losses"`
}

func (s server) dashboard(c *gin.Context) {
	var data dashboardData
	if s.readReport(c, func(tx *gorm.DB) error {
		return data.load(tx, time.Now().UTC())
	}) {
		c.JSON(http.StatusOK, data)
	}
}

// 只读已发布的小时和日汇总。时间序列最多两天，昨日仅供完整小时的同期比较。
func (d *dashboardData) load(tx *gorm.DB, now time.Time) error {
	start := telephony.CallDay(now)
	end, previous := start.AddDate(0, 0, 1), start.AddDate(0, 0, -1)
	d.Day, d.ObservedAt = start.Format(time.DateOnly), now.UTC()
	d.Customers, d.Losses = []customerVolume{}, []lossTrunk{}
	var err error
	d.Status, err = report.ReadStatus(tx, start.UTC(), end.UTC())
	if err != nil {
		return err
	}
	yesterday, err := report.ReadStatus(tx, previous.UTC(), start.UTC())
	if err != nil {
		return err
	}
	d.PreviousReady = yesterday.Initialized && yesterday.Backfill == 0 && yesterday.Rebuild == 0 && yesterday.Pending == 0
	q := reportQuery{group: "hour", filter: callFilter{from: previous, until: end}}
	d.Hours, err = q.statistics(tx)
	if err != nil {
		return err
	}
	q.filter.direction = "outbound"
	d.Outbound, err = q.statistics(tx)
	if err != nil {
		return err
	}
	q = reportQuery{group: "failure", filter: callFilter{from: start, until: end}}
	d.Failures, err = q.statistics(tx)
	if err != nil {
		return err
	}
	// 先取话务量前五名，再匹配当前名称。历史编码失去关联时仍参与汇总。
	if err := tx.Raw(`SELECT v.code, COALESCE(a.name,'') AS name, v.calls FROM (
		SELECT account AS code, SUM(calls) AS calls FROM report_buckets
		WHERE grain=? AND period=? GROUP BY account ORDER BY calls DESC, account LIMIT 5
	) AS v LEFT JOIN accounts AS a ON a.code=v.code ORDER BY v.calls DESC,v.code`, report.Day, start.UTC()).Scan(&d.Customers).Error; err != nil {
		return err
	}
	return tx.Raw(`SELECT carrier, SUM(profit)*0.000001 AS profit, COUNT(*) OVER() AS total
		FROM report_buckets WHERE grain=? AND period=? AND direction='outbound' AND carrier<>''
		GROUP BY carrier HAVING SUM(profit)<0 ORDER BY SUM(profit),carrier LIMIT 3`, report.Day, start.UTC()).Scan(&d.Losses).Error
}

func (s server) dashboardLive(c *gin.Context) {
	counts, err := s.monitor.Counts(c.Request.Context())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": liveCallError(err)})
		return
	}
	c.JSON(http.StatusOK, counts)
}

func (s server) dashboardAccess(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	var counts telephony.AccessCounts
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return counts.Load(tx, s.opensipsDatabase)
	}, &callReadOnly)
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusOK, counts)
}

type balanceAlert struct {
	Name      string        `json:"name"`
	Code      string        `json:"code"`
	Balance   billing.Money `json:"balance"`
	Threshold billing.Money `json:"threshold"`
	Total     int64         `json:"total"`
}

type dashboardAlerts struct {
	Customers []balanceAlert `json:"customers"`
	Carriers  []balanceAlert `json:"carriers"`
	Failed    int            `json:"failed"`
	Trunks    []string       `json:"trunks"`
	Unknown   int            `json:"unknown"`
}

// 告警只展示数量和最需关注的三个对象，不下发完整账户、路由及费率配置。
func (s server) dashboardAlerts(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	alerts := dashboardAlerts{Customers: []balanceAlert{}, Carriers: []balanceAlert{}, Trunks: []string{}}
	var trunks []telephony.Trunk
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Raw(`SELECT name, code, balance, COUNT(*) OVER() AS total FROM accounts
			WHERE enabled=1 AND balance<0 ORDER BY balance,id LIMIT 3`).Scan(&alerts.Customers).Error; err != nil {
			return err
		}
		if err := tx.Raw(`SELECT name, number AS code, balance, alert_threshold AS threshold, COUNT(*) OVER() AS total
			FROM carrier_accounts WHERE enabled=1 AND balance<alert_threshold ORDER BY balance,id LIMIT 3`).Scan(&alerts.Carriers).Error; err != nil {
			return err
		}
		return tx.Select("id", "code", "allow_send", "source_ip", "gateway_ip", "gateway_port", "gateway_proto").
			Where("kind='carrier' AND allow_send=1 AND access_mode='fixed'").Order("id").Find(&trunks).Error
	}, &callReadOnly)
	if err != nil {
		s.failure(c, err)
		return
	}
	status := s.trunkOptions.status(trunks, time.Now())
	for _, trunk := range trunks {
		switch status[strconv.FormatUint(trunk.ID, 10)].Outbound {
		case "failed":
			alerts.Failed++
			if len(alerts.Trunks) < 3 {
				alerts.Trunks = append(alerts.Trunks, trunk.Code)
			}
		case "":
			alerts.Unknown++
		}
	}
	c.JSON(http.StatusOK, alerts)
}
