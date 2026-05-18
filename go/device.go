package main

import (
	"context"
	"math/rand"
	"net"
	"strings"
	"sync/atomic"
	"time"
)

// Device é um rastreador GPS103 simulado. Cada Device roda numa goroutine
// própria e mantém uma conexão TCP com o servidor alvo.
type Device struct {
	imei   string
	route  []LatLng
	jitter LatLng // deslocamento fixo por dispositivo, evita pontos empilhados
	cfg    *Config
	stats  *Stats
	rng    *rand.Rand

	pos    int
	engine atomic.Bool
}

func newDevice(imei string, route []LatLng, cfg *Config, stats *Stats, seed int64) *Device {
	rng := rand.New(rand.NewSource(seed))
	d := &Device{
		imei:  imei,
		route: route,
		cfg:   cfg,
		stats: stats,
		rng:   rng,
		jitter: LatLng{
			Lat: (rng.Float64() - 0.5) * cfg.JitterDeg,
			Lng: (rng.Float64() - 0.5) * cfg.JitterDeg,
		},
	}
	d.engine.Store(true)
	return d
}

// run mantém o dispositivo conectado, reconectando em caso de queda.
func (d *Device) run(ctx context.Context) {
	for ctx.Err() == nil {
		conn, err := (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, "tcp", d.cfg.Addr)
		if err != nil {
			d.stats.onDialError()
			if !d.sleep(ctx, d.cfg.ReconnectDelay) {
				return
			}
			continue
		}

		d.stats.onConnect()
		d.serve(ctx, conn)
		conn.Close()
		d.stats.onDisconnect()

		if !d.cfg.Reconnect {
			return
		}
		if !d.sleep(ctx, d.cfg.ReconnectDelay) {
			return
		}
	}
}

// serve trata uma conexão: login, espera o LOAD e envia posições.
func (d *Device) serve(ctx context.Context, conn net.Conn) {
	if _, err := conn.Write([]byte(buildLogin(d.imei))); err != nil {
		d.stats.onWriteError()
		return
	}

	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	loadCh := make(chan struct{}, 1)
	go d.reader(connCtx, conn, cancel, loadCh)

	// Aguarda o LOAD do servidor; se não vier em LoadTimeout, começa mesmo assim.
	select {
	case <-connCtx.Done():
		return
	case <-loadCh:
	case <-time.After(d.cfg.LoadTimeout):
	}

	// Desalinha o início entre dispositivos para diluir o pico de envio.
	if !d.sleep(connCtx, time.Duration(d.rng.Int63n(int64(d.cfg.Interval)))) {
		return
	}

	for connCtx.Err() == nil {
		d.sendPosition(conn, "tracker")

		if d.engine.Load() {
			d.pos += 2
		}

		var wait time.Duration
		if d.pos >= len(d.route) {
			d.pos = 0
			wait = d.cfg.EndPause
		} else {
			// Intervalo base + jitter de até 3s, igual ao emulador Node.
			wait = d.cfg.Interval + time.Duration(d.rng.Int63n(int64(3*time.Second)))
		}

		if !d.sleep(connCtx, wait) {
			return
		}
	}
}

// reader consome dados do servidor e trata comandos GPS103.
func (d *Device) reader(ctx context.Context, conn net.Conn, cancel context.CancelFunc, loadCh chan<- struct{}) {
	defer cancel()
	buf := make([]byte, 4096)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			return
		}
		data := string(buf[:n])

		if strings.Contains(data, "LOAD") {
			select {
			case loadCh <- struct{}{}:
			default:
			}
		}

		switch parseCommand(data) {
		case "J": // bloquear
			d.stats.onCommandRecv()
			d.sendPosition(conn, "jt")
		case "K": // desbloquear
			d.stats.onCommandRecv()
			d.sendPosition(conn, "kt")
		case "I": // desligar motor
			d.stats.onCommandRecv()
			d.engine.Store(false)
		case "E": // ligar motor
			d.stats.onCommandRecv()
			d.engine.Store(true)
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// sendPosition monta e envia uma mensagem de posição para a posição atual.
func (d *Device) sendPosition(conn net.Conn, event string) {
	idx := d.pos
	if idx >= len(d.route) {
		idx = len(d.route) - 1
	}
	p := d.route[idx]
	p.Lat += d.jitter.Lat
	p.Lng += d.jitter.Lng

	course := 0.0
	if idx > 0 {
		prev := d.route[idx-1]
		course = angle360(prev.Lat, prev.Lng, d.route[idx].Lat, d.route[idx].Lng)
	}

	speed := 0
	if event == "tracker" && idx > 0 && idx < len(d.route)-1 && d.engine.Load() {
		speed = d.rng.Intn(29) + 4
	}

	msg := buildPosition(d.imei, event, p, speed, course, d.engine.Load())
	if _, err := conn.Write([]byte(msg)); err != nil {
		d.stats.onWriteError()
		return
	}
	d.stats.onMessageSent()
}

// sleep dorme por d, retornando false se o contexto for cancelado antes.
func (d *Device) sleep(ctx context.Context, dur time.Duration) bool {
	if dur <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(dur)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
