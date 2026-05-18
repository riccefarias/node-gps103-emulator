package main

import (
	"context"
	"sync/atomic"
	"time"
)

// Stats agrega contadores globais do stress test (acesso lock-free).
type Stats struct {
	connected   int64 // gauge: conexões ativas
	dialErrors  int64
	writeErrors int64
	disconnects int64
	msgsSent    int64
	cmdsRecv    int64
}

func (s *Stats) onConnect()     { atomic.AddInt64(&s.connected, 1) }
func (s *Stats) onDisconnect()  { atomic.AddInt64(&s.connected, -1); atomic.AddInt64(&s.disconnects, 1) }
func (s *Stats) onDialError()   { atomic.AddInt64(&s.dialErrors, 1) }
func (s *Stats) onWriteError()  { atomic.AddInt64(&s.writeErrors, 1) }
func (s *Stats) onMessageSent() { atomic.AddInt64(&s.msgsSent, 1) }
func (s *Stats) onCommandRecv() { atomic.AddInt64(&s.cmdsRecv, 1) }

// report imprime as estatísticas periodicamente até o contexto ser cancelado.
func (s *Stats) report(ctx context.Context, target int, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	lastMsgs := atomic.LoadInt64(&s.msgsSent)
	lastTime := time.Now()

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			msgs := atomic.LoadInt64(&s.msgsSent)
			elapsed := now.Sub(lastTime).Seconds()
			rate := float64(msgs-lastMsgs) / elapsed
			lastMsgs, lastTime = msgs, now

			logf("conectados=%d/%d  msgs=%d (%.0f/s)  cmds=%d  reconexoes=%d  erros_dial=%d  erros_write=%d",
				atomic.LoadInt64(&s.connected), target,
				msgs, rate,
				atomic.LoadInt64(&s.cmdsRecv),
				atomic.LoadInt64(&s.disconnects),
				atomic.LoadInt64(&s.dialErrors),
				atomic.LoadInt64(&s.writeErrors),
			)
		}
	}
}
