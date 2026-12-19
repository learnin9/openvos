package notification

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

func (s Store) seal(name, value string) ([]byte, error) {
	box, err := s.box(true)
	if err != nil {
		return nil, err
	}
	return box.Seal(nil, nil, []byte(value), []byte(name)), nil
}

func (s Store) open(name string, value []byte) (string, error) {
	if len(value) == 0 {
		return "", nil
	}
	box, err := s.box(false)
	if err != nil {
		return "", err
	}
	plain, err := box.Open(nil, nil, value, []byte(name))
	return string(plain), err
}

func (s Store) box(create bool) (cipher.AEAD, error) {
	key, err := os.ReadFile(s.KeyFile)
	if errors.Is(err, os.ErrNotExist) && create {
		if err := writeKey(s.KeyFile); err != nil {
			return nil, err
		}
		key, err = os.ReadFile(s.KeyFile)
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("通知密钥文件格式错误")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func writeKey(path string) error {
	if path == "" {
		return errors.New("未设置通知密钥文件路径")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".openvos-notify-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	_, writeErr := file.Write(key)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	err = os.Link(file.Name(), path)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	return err
}
