package api

import (
	"slices"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/account"
	"openvos/internal/billing"
	"openvos/internal/telephony"
)

type historyResult[T any] struct {
	Rows       []T         `json:"rows"`
	More       bool        `json:"more"`
	Pagination *pagination `json:"pagination,omitempty"`
}

func historyRows[T any](query *gorm.DB, c *gin.Context) (historyResult[T], error) {
	p, err := parsePageRequest(c)
	result := historyResult[T]{Rows: []T{}}
	if err != nil {
		return result, err
	}
	if p.page == 0 {
		if p.before != 0 {
			query = query.Where("id < ?", p.before)
		}
		if err := query.Order("id DESC").Limit(p.size + 1).Find(&result.Rows).Error; err != nil {
			return result, err
		}
		result.More = len(result.Rows) > p.size
		result.Rows = result.Rows[:min(p.size, len(result.Rows))]
		return result, nil
	}
	err = query.Transaction(func(tx *gorm.DB) error {
		var total int64
		if err := tx.Session(&gorm.Session{}).Count(&total).Error; err != nil {
			return err
		}
		info := pageInfo(p.page, total, p.size)
		result.Pagination, result.More = info, info.Page < info.Pages
		if total == 0 {
			return nil
		}
		offset := (info.Page - 1) * int64(p.size)
		limit := min(int64(p.size), total-offset)
		order := "id DESC"
		if reverseOffset := total - offset - limit; reverseOffset < offset {
			offset, order = reverseOffset, "id ASC"
		}
		if err := tx.Order(order).Offset(int(offset)).Limit(int(limit)).Find(&result.Rows).Error; err != nil {
			return err
		}
		if order == "id ASC" {
			slices.Reverse(result.Rows)
		}
		return nil
	}, &callReadOnly)
	return result, err
}

func historyPage[T any](s server, c *gin.Context, query *gorm.DB) {
	result, err := historyRows[T](query, c)
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(200, result)
}

type access struct {
	Mappings        []telephony.NumberMapping `json:"mappings"`
	Accounts        []account.Account         `json:"accounts"`
	Extensions      []telephony.Extension     `json:"extensions"`
	Trunks          []telephony.Trunk         `json:"trunks"`
	Inbound         []telephony.InboundRoute  `json:"inbound"`
	Outbound        []telephony.OutboundRoute `json:"outbound"`
	RateGroups      []billing.RateGroup       `json:"rateGroups"`
	Rates           []billing.Rate            `json:"rates"`
	CarrierAccounts []billing.CarrierAccount  `json:"carrierAccounts"`
}

// 同一事务读取小型单站点配置，避免账户、路由和选择列表版本不一致。
func (s server) snapshot(c *gin.Context) {
	data := access{Extensions: []telephony.Extension{}}
	err := s.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		for _, rows := range []any{&data.Accounts, &data.Trunks, &data.Inbound, &data.Outbound, &data.RateGroups, &data.Rates, &data.CarrierAccounts, &data.Mappings} {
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
