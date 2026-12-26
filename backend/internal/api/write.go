package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"openvos/internal/billing"
	"openvos/internal/telephony"
	"openvos/internal/validation"
)

func decode(c *gin.Context, v any) bool {
	return decodeLimited(c, v, 8192)
}

func decodeLimited(c *gin.Context, v any, limit int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	dec.DisallowUnknownFields()
	if c.ContentType() != "application/json" || dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		c.JSON(400, gin.H{"error": "请检查输入字段和数据格式"})
		return false
	}
	return true
}

func (s server) failure(c *gin.Context, err error) {
	var input validation.Error
	var sql *mysql.MySQLError
	if errors.As(err, &input) {
		c.JSON(400, gin.H{"error": input.Error()})
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(404, gin.H{"error": "未找到记录或没有可用路由"})
		return
	}
	if errors.Is(err, telephony.ErrTrunkInUse) || errors.Is(err, telephony.ErrMappingNeedsReview) ||
		errors.Is(err, telephony.ErrHistoricalCode) || errors.Is(err, billing.ErrReferenceConflict) {
		c.JSON(409, gin.H{"error": err.Error()})
		return
	}
	if errors.As(err, &sql) {
		switch sql.Number {
		case 1062:
			if strings.HasPrefix(c.FullPath(), "/api/trunks") {
				c.JSON(409, gin.H{"error": "中继编码、固定来源或 SIP 注册账号与现有记录冲突"})
				return
			}
			if strings.HasPrefix(c.FullPath(), "/api/mappings") {
				c.JSON(409, gin.H{"error": "该客户中继的呼入主叫或该账户的话机号码已被映射"})
				return
			}
			if c.FullPath() == "/api/carrierAccounts" || c.FullPath() == "/api/carrierAccounts/:id" {
				c.JSON(409, gin.H{"error": "同一运营商的结算账号已存在"})
				return
			}
			if c.FullPath() == "/api/inbound" || c.FullPath() == "/api/inbound/:id" {
				c.JSON(409, gin.H{"error": "该来源运营商已有相同 DID 的呼入路由"})
				return
			}
			if c.FullPath() == "/api/outbound" || c.FullPath() == "/api/outbound/:id" {
				c.JSON(409, gin.H{"error": "该账户已有相同号码前缀和优先级的呼出路由"})
				return
			}
			if c.FullPath() == "/api/recharges" {
				c.JSON(409, gin.H{"error": billing.ErrReferenceConflict.Error()})
				return
			}
			if c.FullPath() == "/api/rates" || c.FullPath() == "/api/rates/:id" {
				c.JSON(409, gin.H{"error": "组内主被叫前缀组合已存在，请编辑已有费率"})
				return
			}
			if c.FullPath() == "/api/rateGroups" || c.FullPath() == "/api/rateGroups/:id" {
				c.JSON(409, gin.H{"error": "同类型的费率组名称已存在"})
				return
			}
			c.JSON(409, gin.H{"error": "记录冲突，请检查编码、号码、来源或路由优先级"})
			return
		case 1451:
			c.JSON(409, gin.H{"error": "此配置仍被路由引用，请先调整相关路由"})
			return
		case 1452, 4025:
			c.JSON(400, gin.H{"error": "请检查账户归属、目标和字段约束"})
			return
		}
		s.log.Error("数据库返回错误", zap.Uint16("code", sql.Number))
	} else {
		s.log.Error("数据库访问失败", zap.String("route", c.FullPath()))
	}
	c.JSON(500, gin.H{"error": "数据库访问失败，请检查服务及授权"})
}

type creator interface{ Create(*gorm.DB) error }
type updater interface{ Update(*gorm.DB, uint64) error }

func (s server) update(newItem func() updater) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseUint(c.Param("id"), 10, 64)
		if err != nil || id == 0 {
			c.Status(http.StatusNotFound)
			return
		}
		item := newItem()
		if !decode(c, item) {
			return
		}
		if entry := auditEntry(c); entry != nil {
			switch input := item.(type) {
			case *billing.MonthlyMinimumInput:
				if input.Amount != nil {
					amount, _ := input.Amount.MarshalText()
					entry.Detail = "调整月最低消费至 " + string(amount) + " 元"
				}
			case *billing.CreditLimitInput:
				if input.Limit != nil {
					limit, _ := input.Limit.MarshalText()
					entry.Detail = "调整运营商欠费额度至 " + string(limit) + " 元"
				}
			case *billing.CarrierUpdate:
				entry.Detail = "修改结算账户资料"
				if input.CheckBalance != nil {
					if *input.CheckBalance {
						entry.Detail += "，开启余额校验"
					} else {
						entry.Detail += "，关闭余额校验"
					}
				}
			case *billing.Binding:
				switch input.Target {
				case "account":
					entry.Detail = "账户销售费率"
				case "customer":
					entry.Detail = "客户中继销售费率"
				case "carrier":
					entry.Detail = "运营商中继成本费率"
				}
			}
		}
		if err := item.Update(s.db.WithContext(c.Request.Context()), id); err != nil {
			s.failure(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func (s server) create(newItem func() creator) gin.HandlerFunc {
	return func(c *gin.Context) {
		item := newItem()
		if !decode(c, item) {
			return
		}
		if err := item.Create(s.db.WithContext(c.Request.Context())); err != nil {
			s.failure(c, err)
			return
		}
		if entry := auditEntry(c); entry != nil {
			statement := &gorm.Statement{DB: s.db}
			if err := statement.Parse(item); err == nil && statement.Schema.PrioritizedPrimaryField != nil {
				id, _ := statement.Schema.PrioritizedPrimaryField.ValueOf(c.Request.Context(), reflect.ValueOf(item))
				entry.TargetID, _ = id.(uint64)
			}
		}
		c.Status(201)
	}
}

var resources = map[string]string{
	"mappings": "number_mappings", "carrierAccounts": "carrier_accounts",
	"accounts": "accounts", "extensions": "extensions", "trunks": "trunks",
	"inbound": "inbound_routes", "outbound": "outbound_routes",
	"rates": "rates", "rateGroups": "rate_groups",
}

func (s server) quote(c *gin.Context) {
	var p telephony.QuoteRequest
	if !decode(c, &p) {
		return
	}
	result, err := p.Preview(s.db.WithContext(c.Request.Context()))
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(200, result)
}

func (s server) switchState(c *gin.Context) {
	table := resources[c.Param("resource")]
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if table == "" || err != nil || id == 0 {
		c.Status(404)
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
		Receive *bool `json:"allowReceive"`
		Send    *bool `json:"allowSend"`
	}
	if !decode(c, &req) {
		return
	}
	fields := map[string]any{}
	if table == "trunks" && req.Enabled == nil {
		if req.Receive != nil {
			fields["allow_receive"] = *req.Receive
		}
		if req.Send != nil {
			fields["allow_send"] = *req.Send
		}
	} else if table != "trunks" && req.Enabled != nil && req.Receive == nil && req.Send == nil {
		fields["enabled"] = *req.Enabled
	}
	if len(fields) == 0 {
		c.JSON(400, gin.H{"error": "请指定有效的启停状态"})
		return
	}
	if entry := auditEntry(c); entry != nil {
		var changes []string
		for _, field := range []struct{ key, label string }{
			{"enabled", ""}, {"allow_receive", "接收"}, {"allow_send", "送话"},
		} {
			if active, ok := fields[field.key].(bool); ok {
				state := "停用"
				if active {
					state = "启用"
				}
				changes = append(changes, state+field.label)
			}
		}
		entry.Detail = strings.Join(changes, "、")
	}
	db := s.db.WithContext(c.Request.Context())
	if table == "number_mappings" && fields["enabled"] == true {
		if err := telephony.EnableMapping(db, id); err != nil {
			s.failure(c, err)
			return
		}
		c.Status(http.StatusNoContent)
		return
	}
	query := db.Table(table).Where("id=?", id)
	if table == "accounts" {
		query = query.Where("closed=0")
	}
	result := query.Updates(fields)
	if result.Error != nil {
		s.failure(c, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		s.failure(c, gorm.ErrRecordNotFound)
		return
	}
	c.Status(204)
}

func (s server) preview(c *gin.Context) {
	var p telephony.Preview
	if !decode(c, &p) {
		return
	}
	result, err := p.Lookup(s.db.WithContext(c.Request.Context()))
	if err != nil {
		var miss telephony.PreviewMiss
		if errors.As(err, &miss) {
			c.JSON(http.StatusNotFound, gin.H{"error": miss.Error()})
			return
		}
		s.failure(c, err)
		return
	}
	if c.Query("numbers") != "1" && p.ExtensionID == 0 && p.CustomerID == 0 && p.Caller == "" {
		c.JSON(200, gin.H{"code": result.Code, "prefix": result.Prefix, "priority": result.Priority})
		return
	}
	c.JSON(200, result)
}

func (s server) previewDial(c *gin.Context) {
	var input struct {
		Rules  *string `json:"rules"`
		Number *string `json:"number"`
	}
	if !decode(c, &input) {
		return
	}
	if input.Rules == nil || input.Number == nil {
		s.failure(c, validation.Error("请提供拨号规则和测试号码，仅校验规则时号码可传空字符串"))
		return
	}
	result, err := telephony.PreviewDial(*input.Rules, *input.Number)
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(http.StatusOK, result)
}
