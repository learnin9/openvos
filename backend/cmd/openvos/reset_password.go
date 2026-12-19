package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/term"

	"openvos/internal/auth"
	"openvos/internal/config"
)

func resetAdminPassword(cfg config.Config) error {
	password, err := promptAdminPassword()
	if err != nil {
		return err
	}
	defer clear(password)

	db, err := cfg.Connect()
	if err != nil {
		return err
	}
	pool, err := db.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := auth.ResetPassword(db, password); err != nil {
		return err
	}
	fmt.Fprintln(os.Stdout, "admin 密码已重置，请使用新密码登录。")
	return nil
}

func promptAdminPassword() ([]byte, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return nil, errors.New("重置密码需要在交互式终端运行")
	}
	interrupt := make(chan os.Signal, 1)
	done := make(chan struct{})
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)
	defer close(done)
	go func() {
		select {
		case <-interrupt:
			_ = term.Restore(fd, state)
			fmt.Fprintln(os.Stderr)
			os.Exit(130)
		case <-done:
		}
	}()

	read := func(prompt string) ([]byte, error) {
		fmt.Fprint(os.Stderr, prompt)
		password, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return password, err
	}
	password, err := read("请输入 admin 新密码（至少 8 个字符）：")
	if err != nil {
		return nil, fmt.Errorf("读取新密码失败，%w", err)
	}
	confirmation, err := read("请再次输入新密码：")
	defer clear(confirmation)
	if err != nil {
		clear(password)
		return nil, fmt.Errorf("读取确认密码失败，%w", err)
	}
	if !bytes.Equal(password, confirmation) {
		clear(password)
		return nil, errors.New("两次输入的密码不一致")
	}
	return password, nil
}
