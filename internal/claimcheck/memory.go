package claimcheck

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

type Memory struct {
	Bucket string

	mu      sync.Mutex
	objects map[string][]byte
}

func (m *Memory) PutJSON(_ context.Context, key string, v any) (Ref, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return Ref{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.objects == nil {
		m.objects = map[string][]byte{}
	}
	m.objects[key] = body
	return Ref{Bucket: m.Bucket, Key: key}, nil
}

func (m *Memory) GetJSON(_ context.Context, ref Ref, v any) error {
	m.mu.Lock()
	body, ok := m.objects[ref.Key]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("no object at %s", ref.Key)
	}
	return json.Unmarshal(body, v)
}
