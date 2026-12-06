package cache

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

const timeout = 100 * time.Millisecond

type Store struct {
	client     *redis.Client
	ttl        time.Duration
	retryAfter atomic.Int64
}

func New(addr, password string, ttl time.Duration) *Store {
	s := &Store{ttl: ttl}
	if addr != "" {
		s.client = redis.NewClient(&redis.Options{
			Addr: addr, Password: password, MaxRetries: -1, DialTimeout: timeout,
			ReadTimeout: timeout, WriteTimeout: timeout, PoolTimeout: timeout, ContextTimeoutEnabled: true,
		})
	}
	return s
}

func (s *Store) Enabled() bool { return s.client != nil }

func (s *Store) Available() bool {
	return s.Enabled() && time.Now().UnixNano() >= s.retryAfter.Load()
}

func (s *Store) Get(ctx context.Context, key string) ([]byte, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	value, err := s.client.Get(ctx, key).Bytes()
	if err == redis.Nil {
		return nil, false, nil
	}
	if err != nil {
		s.backoff()
		return nil, false, err
	}
	return value, true, nil
}

func (s *Store) Set(ctx context.Context, key string, body []byte) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	err := s.client.Set(ctx, key, body, s.ttl).Err()
	if err != nil {
		s.backoff()
	}
	return err
}

func (s *Store) backoff() { s.retryAfter.Store(time.Now().Add(time.Second).UnixNano()) }

func (s *Store) Close() error {
	if s.client == nil {
		return nil
	}
	return s.client.Close()
}
