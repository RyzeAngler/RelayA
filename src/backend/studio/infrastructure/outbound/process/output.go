package process

import "sync"

type boundedOutput struct {
	mu    sync.Mutex
	value []byte
}

func (b *boundedOutput) Write(value []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	count := len(value)
	b.value = append(b.value, value...)
	if len(b.value) > 12000 {
		b.value = append([]byte(nil), b.value[len(b.value)-12000:]...)
	}
	return count, nil
}
func (b *boundedOutput) String() string { b.mu.Lock(); defer b.mu.Unlock(); return string(b.value) }
