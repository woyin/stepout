package server

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

const (
	passkeyChallengeBytes = 24
	passkeyChallengeTTL   = 5 * time.Minute
	passkeyMaxChallenges  = 128
)

var (
	errPasskeyChallengeFull = errors.New("passkey challenge store full")
	errPasskeyRandom        = errors.New("passkey random failure")
)

// passkeyChallenge 描述一次性注册或登录挑战及其有界过期时间。
type passkeyChallenge struct {
	kind    string
	name    string
	session webauthn.SessionData
	expires time.Time
}

// passkeyChallenges 在内存中保存一次性挑战，所有访问由互斥锁保护。
type passkeyChallenges struct {
	mu    sync.Mutex
	items map[string]passkeyChallenge
}

// newPasskeyChallenges 创建空的一次性挑战存储。
func newPasskeyChallenges() *passkeyChallenges {
	return &passkeyChallenges{items: map[string]passkeyChallenge{}}
}

// put 生成随机挑战标识并保存会话数据，过期或超出容量时拒绝。
func (c *passkeyChallenges) put(kind, name string, session webauthn.SessionData, now time.Time) (string, error) {
	raw := make([]byte, passkeyChallengeBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", errPasskeyRandom
	}
	id := base64.RawURLEncoding.EncodeToString(raw)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(now)
	if len(c.items) >= passkeyMaxChallenges {
		return "", errPasskeyChallengeFull
	}
	c.items[id] = passkeyChallenge{
		kind: kind, name: name, session: session, expires: now.Add(passkeyChallengeTTL),
	}
	return id, nil
}

// take 原子取出并删除挑战标识，类型不符或已过期时返回 false 防重放。
func (c *passkeyChallenges) take(id, kind string, now time.Time) (passkeyChallenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item, ok := c.items[id]
	if !ok {
		return passkeyChallenge{}, false
	}
	delete(c.items, id)
	if item.kind != kind || !item.expires.After(now) {
		return passkeyChallenge{}, false
	}
	return item, true
}

// pruneLocked 清理已过期挑战，调用方必须持有互斥锁。
func (c *passkeyChallenges) pruneLocked(now time.Time) {
	for id, item := range c.items {
		if !item.expires.After(now) {
			delete(c.items, id)
		}
	}
}
