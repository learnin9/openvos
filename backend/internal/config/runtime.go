package config

import (
	"errors"
	"fmt"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func (c Config) Logger() (*zap.Logger, func(), error) {
	level, err := zapcore.ParseLevel(c.Log.Level)
	if err != nil {
		return nil, nil, err
	}
	output := &lumberjack.Logger{
		Filename:   c.Log.File,
		MaxSize:    c.Log.MaxSize,
		MaxAge:     c.Log.MaxAge,
		MaxBackups: c.Log.MaxBackups,
		Compress:   c.Log.Compress,
	}
	encoder := zap.NewProductionEncoderConfig()
	encoder.EncodeTime = zapcore.ISO8601TimeEncoder
	log := zap.New(zapcore.NewCore(zapcore.NewJSONEncoder(encoder), zapcore.AddSync(output), level))
	return log, func() { _ = log.Sync(); _ = output.Close() }, nil
}

func (c Config) Connect() (*gorm.DB, error) {
	return c.connect(5 * time.Second)
}

// 仅供串行汇总使用，历史小时扫描不占用呼叫授权和结算的连接池。
func (c Config) ConnectReports() (*gorm.DB, error) {
	c.Database.MaxOpenConns = 1
	c.Database.MaxIdleConns = 1
	return c.connect(90 * time.Second)
}

func (c Config) connect(readTimeout time.Duration) (*gorm.DB, error) {
	opt := driver.NewConfig()
	opt.User, opt.Passwd = c.Database.User, c.Database.Password
	opt.Net, opt.Addr, opt.DBName = "tcp", c.Database.Address, c.Database.Name
	opt.ParseTime = true
	opt.ClientFoundRows = true
	opt.Timeout, opt.ReadTimeout, opt.WriteTimeout = 3*time.Second, readTimeout, 5*time.Second
	// 禁止输出带有认证摘要的 SQL。
	db, err := gorm.Open(mysql.Open(opt.FormatDSN()), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		return nil, connectionError(err, c.Database.Name)
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(c.Database.MaxOpenConns)
	pool.SetMaxIdleConns(c.Database.MaxIdleConns)
	pool.SetConnMaxLifetime(time.Duration(c.Database.ConnMaxLifetimeSeconds) * time.Second)
	pool.SetConnMaxIdleTime(time.Duration(c.Database.ConnMaxIdleTimeSeconds) * time.Second)
	return db, nil
}

func connectionError(err error, name string) error {
	var serverError *driver.MySQLError
	if errors.As(err, &serverError) {
		switch serverError.Number {
		case 1044:
			return fmt.Errorf("MariaDB 拒绝访问业务库 %q，请检查 [database] 中账号的授权", name)
		case 1045, 1698:
			return errors.New("MariaDB 认证失败，请检查 [database] 的 user、password 和账号的 TCP 登录权限")
		case 1049:
			return fmt.Errorf("MariaDB 中缺少业务库 %q，请核对 [database] 的 name 和基础数据库初始化，参见 docs/database.md", name)
		}
	}
	return errors.New("无法连接 MariaDB，请检查 [database] 的 address 和服务状态")
}
