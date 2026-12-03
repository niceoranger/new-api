package common

import (
	"context"
	"math"
	"runtime/debug"
	"time"

	"github.com/bytedance/gopkg/util/gopool"
)

var relayGoPool gopool.Pool

func init() {
	relayGoPool = gopool.NewPool("gopool.RelayPool", math.MaxInt32, gopool.NewConfig())
	relayGoPool.SetPanicHandler(func(ctx context.Context, i any) {
		if stopChan, ok := ctx.Value("stop_chan").(chan bool); ok {
			SafeSendBool(stopChan, true)
		}
		SysError(LogText("panic in gopool.RelayPool: %v", i))
	})
}

func RelayCtxGo(ctx context.Context, f func()) {
	relayGoPool.CtxGo(ctx, f)
}

// ForeverGo runs a loop that is meant to run for the life of the process in
// its own goroutine, and starts it again when it returns or panics. A panic in
// such a loop used to take the whole process down when it ran on a bare
// goroutine, or to stop the loop for good when it ran on the worker pool.
// The restart is delayed by a growing interval so a loop that fails at once
// is not restarted in a tight loop.
func ForeverGo(name string, loop func()) {
	gopool.Go(func() {
		backoff := time.Second
		for {
			started := time.Now()
			func() {
				defer func() {
					if r := recover(); r != nil {
						SysError(LogText("background loop %s panicked: %v\n%s", name, r, debug.Stack()))
					}
				}()
				loop()
			}()
			if time.Since(started) > time.Minute {
				backoff = time.Second
			}
			SysError(LogText("background loop %s stopped, restarting in %s", name, backoff))
			time.Sleep(backoff)
			backoff = min(backoff*2, time.Minute)
		}
	})
}
