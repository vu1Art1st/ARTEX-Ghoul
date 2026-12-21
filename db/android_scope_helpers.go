// Adapted from BaaRai/ARTEX@95c5cea db/task_scope.go (Android coverage helpers).
package db

import (
	"fmt"
	"strings"
)

func NormalizeAndroidPackage(raw string) (string, error) {
	p := strings.ToLower(strings.TrimSpace(raw))
	if p == "" || len(p) > 200 || strings.HasPrefix(p, ".") || strings.HasSuffix(p, ".") || strings.Contains(p, "..") {
		return "", fmt.Errorf("invalid Android package id: %q", raw)
	}
	parts := strings.Split(p, ".")
	if len(parts) < 2 {
		return "", fmt.Errorf("invalid Android package id %q: expected at least two dot-separated segments", raw)
	}
	for _, part := range parts {
		if part == "" {
			return "", fmt.Errorf("invalid Android package id: %q", raw)
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			alpha := (c >= 'a' && c <= 'z') || c == '_'
			digit := c >= '0' && c <= '9'
			if i == 0 && !alpha {
				return "", fmt.Errorf("invalid Android package id %q: each segment must start with a letter or underscore", raw)
			}
			if !alpha && !digit {
				return "", fmt.Errorf("invalid Android package id: %q", raw)
			}
		}
	}
	return p, nil
}

func (s *AssetStore) AppInDeclaredScope(taskID int64, pkg string) (bool, error) {
	if s == nil || s.db == nil || taskID <= 0 {
		return false, nil
	}
	p, err := NormalizeAndroidPackage(pkg)
	if err != nil {
		return false, err
	}
	var ok bool
	err = s.db.QueryRow(`SELECT EXISTS (SELECT 1 FROM task_scope WHERE task_id=$1 AND kind='app' AND source <> 'auto' AND value=$2)`, taskID, p).Scan(&ok)
	return ok, err
}
