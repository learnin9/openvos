package api

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/billing"
	"openvos/internal/telephony"
)

func historyPage[T any](s server, c *gin.Context, query *gorm.DB) {
	if before := c.Query("before"); before != "" {
		id, err := strconv.ParseUint(before, 10, 64)
		if err != nil || id == 0 {
			c.JSON(400, gin.H{"error": "分页参数错误"})
			return
		}
		query = query.Where("id < ?", id)
	}
	var rows []T
	if err := query.Order("id DESC").Limit(21).Find(&rows).Error; err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(200, gin.H{"rows": rows[:min(20, len(rows))], "more": len(rows) > 20})
}

type access struct {
	Accounts   []account.Account         `json:"accounts"`
	Extensions []telephony.Extension     `json:"extensions"`
	Trunks     []telephony.Trunk         `json:"trunks"`
	Inbound    []telephony.InboundRoute  `json:"inbound"`
	Outbound   []telephony.OutboundRoute `json:"outbound"`
	RateGroups []billing.RateGroup       `json:"rateGroups"`
	Rates      []billing.Rate            `json:"rates"`
}

// 同一事务读取小型单站点配置，避免账户、路由和选择列表版本不一致。
func (s server) snapshot(c *gin.Context) {
	data := access{Extensions: []telephony.Extension{}}
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		for _, rows := range []any{&data.Accounts, &data.Trunks, &data.Inbound, &data.Outbound, &data.RateGroups, &data.Rates} {
			if err := tx.Order("id DESC").Find(rows).Error; err != nil {
				return err
			}
		}
		return telephony.Extensions(tx, s.opensipsDatabase, &data.Extensions)
	})
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(200, data)
}

func (s server) onlineExtensions(c *gin.Context) {
	ids, err := telephony.OnlineExtensionIDs(s.db.WithContext(c.Request.Context()), s.opensipsDatabase)
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(200, ids)
}
