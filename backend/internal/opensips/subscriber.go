package opensips

import (
	"crypto/sha256"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 仅写入 RFC 7616 SHA-256 HA1，原生 subscriber 的密码和摘要均不回读。
func AddSubscriber(tx *gorm.DB, database, user, domain, password string) error {
	digest := sha256.Sum256([]byte(user + ":" + domain + ":" + password))
	table := clause.Table{Name: database + ".subscriber"}
	return tx.Exec("INSERT INTO ? (username,domain,ha1_sha256) VALUES (?,?,?)", table, user, domain, fmt.Sprintf("%x", digest)).Error
}

func RegistrationAllowed(db *gorm.DB, user, domain string) (bool, error) {
	var allowed bool
	err := db.Raw(`SELECT EXISTS(SELECT 1 FROM extensions e JOIN accounts a ON a.id=e.account_id
 WHERE e.username=? AND e.domain=? AND e.enabled=1 AND a.enabled=1)`, user, domain).Scan(&allowed).Error
	return allowed, err
}
