package opensips

import (
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"openvos/internal/billing"
	"openvos/internal/validation"
)

const ErrRegistered = validation.Error("话机仍有有效注册，请等待原注册过期后重试")
const ErrSubscriberMismatch = validation.Error("话机与 OpenSIPS 订户不一致，请核对号码和域名")

func SubscriberExists(tx *gorm.DB, database, user, domain string) (bool, error) {
	table := clause.Table{Name: database + ".subscriber"}
	var exists bool
	err := tx.Raw("SELECT EXISTS(SELECT 1 FROM ? WHERE username=? AND domain=?)", table, user, domain).Scan(&exists).Error
	return exists, err
}

func CheckUnregistered(tx *gorm.DB, database, user, domain string) error {
	table := clause.Table{Name: database + ".location"}
	var online bool
	err := tx.Raw("SELECT EXISTS(SELECT 1 FROM ? WHERE username=? AND domain=? AND expires>UNIX_TIMESTAMP())",
		table, user, domain).Scan(&online).Error
	if err != nil {
		return err
	}
	if online {
		return ErrRegistered
	}
	return nil
}

func RemoveSubscriber(tx *gorm.DB, database, user, domain string) error {
	table := clause.Table{Name: database + ".subscriber"}
	result := tx.Exec("DELETE FROM ? WHERE username=? AND domain=?", table, user, domain)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return ErrSubscriberMismatch
	}
	return nil
}

// 写入 OpenSIPS 使用的 HA1，MD5 用于兼容旧话机。
func AddSubscriber(tx *gorm.DB, database, user, domain, password string) error {
	table := clause.Table{Name: database + ".subscriber"}
	md5HA1, sha256HA1, sha512HA1 := subscriberDigests(user, domain, password)
	return tx.Exec(`INSERT INTO ? (username, domain, ha1, ha1_sha256, ha1_sha512t256)
 VALUES (?, ?, ?, ?, ?)`, table, user, domain, md5HA1, sha256HA1, sha512HA1).Error
}

func UpdateSubscriber(tx *gorm.DB, database, oldUser, oldDomain, user, domain, password string) error {
	table := clause.Table{Name: database + ".subscriber"}
	md5HA1, sha256HA1, sha512HA1 := subscriberDigests(user, domain, password)
	result := tx.Exec(`UPDATE ? SET username=?, domain=?, ha1=?, ha1_sha256=?, ha1_sha512t256=?, password=''
 WHERE username=? AND domain=?`, table, user, domain, md5HA1, sha256HA1, sha512HA1, oldUser, oldDomain)
	if result.Error != nil {
		return result.Error
	}
	// 原值相同的更新也可能影响零行，只检查订户是否存在。
	if result.RowsAffected == 0 {
		exists, err := SubscriberExists(tx, database, oldUser, oldDomain)
		if err != nil {
			return err
		}
		if !exists {
			return gorm.ErrRecordNotFound
		}
	}
	return nil
}

func subscriberDigests(user, domain, password string) (string, string, string) {
	a1 := []byte(user + ":" + domain + ":" + password)
	return fmt.Sprintf("%x", md5.Sum(a1)),
		fmt.Sprintf("%x", sha256.Sum256(a1)),
		fmt.Sprintf("%x", sha512.Sum512_256(a1))
}

func RegistrationAllowed(db *gorm.DB, user, domain string) (bool, error) {
	var allowed bool
	err := db.Raw(`SELECT EXISTS(SELECT 1 FROM extensions e JOIN accounts a ON a.id=e.account_id
 WHERE e.username=? AND e.domain=? AND e.enabled=1 AND a.enabled=1 AND a.closed=0 AND `+
		billing.MonthlyMinimumAllowsService("a")+")", user, domain).Scan(&allowed).Error
	return allowed, err
}
