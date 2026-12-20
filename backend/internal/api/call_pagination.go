package api

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"openvos/internal/telephony"
	"openvos/internal/validation"
)

type pagination struct {
	Page  int64 `json:"page"`
	Pages int64 `json:"pages"`
	Total int64 `json:"total"`
}

type pageRequest struct {
	page   int64
	size   int
	before uint64
}

func parsePageRequest(c *gin.Context) (p pageRequest, err error) {
	switch c.Query("size") {
	case "", "20":
		p.size = 20
	case "10":
		p.size = 10
	case "50":
		p.size = 50
	case "100":
		p.size = 100
	default:
		return p, validation.Error("每页条数请选择 10、20、50 或 100")
	}
	if value := c.Query("before"); value != "" {
		p.before, err = strconv.ParseUint(value, 10, 64)
		if err != nil || p.before == 0 {
			return p, validation.Error("分页参数错误")
		}
	}
	if value := c.Query("page"); value != "" {
		p.page, err = strconv.ParseInt(value, 10, 32)
		if err != nil || p.page < 1 || p.before != 0 {
			return p, validation.Error("分页参数错误")
		}
	}
	return p, nil
}

func pageInfo(page, total int64, size int) *pagination {
	pages := max(int64(1), (total+int64(size)-1)/int64(size))
	return &pagination{Page: min(page, pages), Pages: pages, Total: total}
}

func (s callSource) pageRows(tx *gorm.DB, page int64, size int) ([]telephony.CallRecord, *pagination, error) {
	var total int64
	tables := make([]string, 0, len(s.tables))
	for _, table := range s.tables {
		var count int64
		if err := s.query(tx, table).Count(&count).Error; err != nil {
			return nil, nil, err
		}
		if count > 0 {
			total += count
			tables = append(tables, table)
		}
	}
	pageSize := int64(size)
	info := pageInfo(page, total, size)
	page = info.Page
	s.tables = tables
	if page == 1 {
		rows, err := s.rows(tx, 0, size, true)
		return rows, info, err
	}
	offset := (page - 1) * pageSize
	limit := int(min(pageSize, total-offset))
	order := "id DESC"
	// 从较近的一端定位目标页，末页直接取最旧的一批话单。
	if reverseOffset := total - offset - int64(limit); reverseOffset < offset {
		offset, order = reverseOffset, "id ASC"
	}
	rows := make([]telephony.CallRecord, 0, limit)
	if len(tables) == 1 {
		q := s.query(tx, tables[0]).Omit("RateSnapshot").Preload("Debit")
		if err := q.Order(order).Offset(int(offset)).Limit(limit).Find(&rows).Error; err != nil {
			return nil, nil, err
		}
	} else {
		// 跨在用表和月表时先分页窄列，完整明细只读当前页。
		parts := make([]string, 0, len(tables))
		args := make([]any, 0, len(tables)+2)
		for i, table := range tables {
			parts = append(parts, "(?)")
			args = append(args, s.query(tx, table).Select("id, ? AS table_number", i).Order(order).Limit(int(offset)+limit))
		}
		args = append(args, limit, offset)
		var keys []struct {
			ID          uint64
			TableNumber int
		}
		if err := tx.Raw("SELECT id, table_number FROM ("+strings.Join(parts, " UNION ALL ")+
			") AS matched ORDER BY "+order+" LIMIT ? OFFSET ?", args...).Scan(&keys).Error; err != nil {
			return nil, nil, err
		}
		ids := make([][]uint64, len(tables))
		for _, key := range keys {
			ids[key.TableNumber] = append(ids[key.TableNumber], key.ID)
		}
		for i, table := range tables {
			if len(ids[i]) == 0 {
				continue
			}
			var part []telephony.CallRecord
			if err := tx.Table(table).Omit("RateSnapshot").Preload("Debit").Find(&part, ids[i]).Error; err != nil {
				return nil, nil, err
			}
			rows = append(rows, part...)
		}
	}
	slices.SortFunc(rows, func(a, b telephony.CallRecord) int { return cmp.Compare(b.ID, a.ID) })
	return rows, info, nil
}
