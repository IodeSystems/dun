package aw4

import (
	"errors"
	"os"
	"strings"
)

func readKey(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	k := strings.TrimSpace(string(b))
	if len(k) < 16 {
		return "", errors.New("the key is shorter than 16 characters")
	}
	return k, nil
}
