package api

import (
	"errors"
	"strings"

	"github.com/gin-gonic/gin"

	"openvos/internal/notification"
	"openvos/internal/validation"
)

func (s server) notificationSettings(c *gin.Context) {
	saved, err := notification.Read(s.db.WithContext(c.Request.Context()))
	if err != nil {
		s.failure(c, err)
		return
	}
	c.JSON(200, gin.H{
		"smtp": struct {
			notification.SMTPConfig
			PasswordSet bool `json:"passwordSet"`
		}{saved.SMTP, len(saved.SMTPPassword) > 0},
		"wecom": gin.H{"enabled": saved.WeComEnabled, "configured": len(saved.WeComKey) > 0},
	})
}

func (s server) saveSMTP(c *gin.Context) {
	var input notification.SMTPInput
	if !decode(c, &input) {
		return
	}
	if err := s.notifications.SaveSMTP(s.db.WithContext(c.Request.Context()), input); err != nil {
		s.failure(c, err)
		return
	}
	c.Status(204)
}

func (s server) saveWeCom(c *gin.Context) {
	var input notification.WeComInput
	if !decode(c, &input) {
		return
	}
	if err := s.notifications.SaveWeCom(s.db.WithContext(c.Request.Context()), input); err != nil {
		s.failure(c, err)
		return
	}
	c.Status(204)
}

func (s server) testSMTP(c *gin.Context) {
	var input struct {
		To string `json:"to"`
	}
	if !decode(c, &input) {
		return
	}
	if err := s.notifications.SendTest(c.Request.Context(), s.db.WithContext(c.Request.Context()), strings.TrimSpace(input.To)); err != nil {
		var invalid validation.Error
		if errors.As(err, &invalid) {
			s.failure(c, err)
		} else {
			c.JSON(502, gin.H{"error": err.Error()})
		}
		return
	}
	c.Status(204)
}
