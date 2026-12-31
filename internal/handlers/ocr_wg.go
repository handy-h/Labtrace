package handlers

import (
	"hash/fnv"
	"sync"
	"time"
)

// OCR 后台任务管理：
//   - OCRWaitGroup 跟踪所有后台 OCR goroutine，供优雅关闭时等待；
//   - ocrSem 限制同时调用付费 OCR API 的并发数；
//   - shuttingDown 标志与 WaitGroup 的 Add 在同一把锁下，避免关停
//     Wait() 与新任务 Add() 并发导致的 WaitGroup 误用 panic，
//     关停开始后新任务一律拒绝。
var OCRWaitGroup sync.WaitGroup

var (
	ocrMu           sync.Mutex
	ocrShuttingDown bool
	ocrSem          = make(chan struct{}, 3)
)

// BeginOCRTask registers a background OCR task. It returns false when the
// server is shutting down, in which case the caller must not start OCR.
func BeginOCRTask() bool {
	ocrMu.Lock()
	defer ocrMu.Unlock()
	if ocrShuttingDown {
		return false
	}
	OCRWaitGroup.Add(1)
	return true
}

// EndOCRTask marks a task registered with BeginOCRTask as finished.
func EndOCRTask() {
	OCRWaitGroup.Done()
}

// AcquireOCRSlot blocks until an OCR concurrency slot is free or the
// timeout elapses. Pair every successful acquire with ReleaseOCRSlot.
func AcquireOCRSlot(timeout time.Duration) bool {
	if timeout <= 0 {
		ocrSem <- struct{}{}
		return true
	}
	select {
	case ocrSem <- struct{}{}:
		return true
	case <-time.After(timeout):
		return false
	}
}

func ReleaseOCRSlot() {
	<-ocrSem
}

// ShutdownOCRTasks stops accepting new OCR tasks and waits up to timeout
// for running ones. It reports whether all tasks finished in time.
func ShutdownOCRTasks(timeout time.Duration) bool {
	ocrMu.Lock()
	ocrShuttingDown = true
	ocrMu.Unlock()

	done := make(chan struct{})
	go func() {
		OCRWaitGroup.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// reportLocks stripes per-report mutexes (re-OCR of the same report must
// not run concurrently with itself) without an unbounded lock map.
var reportLocks [64]sync.Mutex

func lockReport(table string, id int64) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(table))
	var b [8]byte
	for i := 0; i < 8; i++ {
		b[i] = byte(id >> (8 * i))
	}
	_, _ = h.Write(b[:])
	mu := &reportLocks[h.Sum32()%uint32(len(reportLocks))]
	mu.Lock()
	return mu.Unlock
}
