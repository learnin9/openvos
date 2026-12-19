package api

import (
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/telephony"
)

type access struct {
	Accounts   []account.Account         `json:"accounts"`
	Extensions []telephony.Extension     `json:"extensions"`
	Trunks     []telephony.Trunk         `json:"trunks"`
	Inbound    []telephony.InboundRoute  `json:"inbound"`
	Outbound   []telephony.OutboundRoute `json:"outbound"`
}

// 同一事务读取小型单站点配置，避免账户、路由和选择列表版本不一致。
func (s server) snapshot(c *gin.Context) {
	data := access{Extensions: []telephony.Extension{}}
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		for _, rows := range []any{&data.Accounts, &data.Trunks, &data.Inbound, &data.Outbound} {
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
