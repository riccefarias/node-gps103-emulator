package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// Config reúne os parâmetros de execução do stress test.
type Config struct {
	Addr           string
	Reconnect      bool
	ReconnectDelay time.Duration
	LoadTimeout    time.Duration
	Interval       time.Duration
	EndPause       time.Duration
	JitterDeg      float64
}

func logf(format string, args ...any) {
	fmt.Printf("%s "+format+"\n", append([]any{time.Now().Format("15:04:05")}, args...)...)
}

// raiseFileLimit eleva o limite de file descriptors (RLIMIT_NOFILE) para
// suportar muitas conexões TCP simultâneas. Linux-only; falhas são apenas avisos.
func raiseFileLimit(needed uint64) {
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		logf("aviso: nao foi possivel ler RLIMIT_NOFILE: %v", err)
		return
	}
	want := needed + 256
	if lim.Cur >= want {
		return
	}
	target := want
	if target > lim.Max {
		target = lim.Max
	}
	lim.Cur = target
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		logf("aviso: nao foi possivel elevar RLIMIT_NOFILE para %d: %v", target, err)
		return
	}
	logf("RLIMIT_NOFILE ajustado para %d (necessario ~%d)", target, want)
	if target < want {
		logf("AVISO: limite de fds (%d) abaixo do necessario; rode com mais privilegios ou ajuste o hard limit", target)
	}
}

func main() {
	host := flag.String("host", "37.27.17.12", "host do servidor GPS103")
	port := flag.Int("port", 5001, "porta do servidor GPS103")
	n := flag.Int("n", 1000, "numero de dispositivos simulados")
	rate := flag.Int("rate", 500, "conexoes por segundo no ramp-up (0 = sem limite)")
	interval := flag.Int("interval", 15, "intervalo base entre posicoes, em segundos")
	endPause := flag.Int("endpause", 300, "pausa ao chegar no fim da rota, em segundos")
	routes := flag.Int("routes", 100, "tamanho do pool de rotas compartilhadas")
	routeWorkers := flag.Int("route-workers", 8, "requisicoes simultaneas ao gerar o pool")
	valhalla := flag.String("valhalla", "https://valhalla1.openstreetmap.de/route", "URL do servico Valhalla")
	imeiBase := flag.String("imei-base", "867111061137921", "IMEI base; cada dispositivo recebe base+indice")
	reconnect := flag.Bool("reconnect", true, "reconectar automaticamente em caso de queda")
	reconnectDelay := flag.Int("reconnect-delay", 5, "espera antes de reconectar, em segundos")
	loadTimeout := flag.Int("load-timeout", 30, "espera maxima pelo LOAD do servidor, em segundos")
	jitter := flag.Float64("jitter", 0.01, "deslocamento aleatorio por dispositivo, em graus")
	statsInterval := flag.Int("stats-interval", 5, "intervalo entre relatorios de stats, em segundos")
	flag.Parse()

	if *n < 1 {
		fmt.Fprintln(os.Stderr, "erro: -n deve ser >= 1")
		os.Exit(1)
	}
	if *routes < 1 {
		fmt.Fprintln(os.Stderr, "erro: -routes deve ser >= 1")
		os.Exit(1)
	}
	imeiNum, err := strconv.ParseUint(*imeiBase, 10, 64)
	if err != nil {
		fmt.Fprintf(os.Stderr, "erro: -imei-base invalido: %v\n", err)
		os.Exit(1)
	}

	cfg := &Config{
		Addr:           fmt.Sprintf("%s:%d", *host, *port),
		Reconnect:      *reconnect,
		ReconnectDelay: time.Duration(*reconnectDelay) * time.Second,
		LoadTimeout:    time.Duration(*loadTimeout) * time.Second,
		Interval:       time.Duration(*interval) * time.Second,
		EndPause:       time.Duration(*endPause) * time.Second,
		JitterDeg:      *jitter,
	}

	raiseFileLimit(uint64(*n))

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	logf("gerando pool de %d rotas via Valhalla...", *routes)
	pool := buildRoutePool(ctx, *valhalla, *routes, *routeWorkers)
	if len(pool) == 0 {
		fmt.Fprintln(os.Stderr, "erro: nao foi possivel gerar nenhuma rota (Valhalla inacessivel?)")
		os.Exit(1)
	}
	logf("pool pronto: %d rotas", len(pool))

	stats := &Stats{}
	go stats.report(ctx, *n, time.Duration(*statsInterval)*time.Second)

	logf("subindo %d dispositivos para %s (rate=%d/s)...", *n, cfg.Addr, *rate)
	var wg sync.WaitGroup
	launch := func(i int) {
		imei := fmt.Sprintf("%015d", imeiNum+uint64(i))
		dev := newDevice(imei, pool[i%len(pool)], cfg, stats, time.Now().UnixNano()+int64(i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			dev.run(ctx)
		}()
	}

	if *rate <= 0 {
		for i := 0; i < *n; i++ {
			launch(i)
		}
	} else {
		// Lança em blocos a cada 100ms para diluir o ramp-up das conexoes.
		chunk := *rate / 10
		if chunk < 1 {
			chunk = 1
		}
		ticker := time.NewTicker(100 * time.Millisecond)
		i := 0
	rampup:
		for i < *n {
			select {
			case <-ctx.Done():
				break rampup
			case <-ticker.C:
				for c := 0; c < chunk && i < *n; c++ {
					launch(i)
					i++
				}
			}
		}
		ticker.Stop()
	}

	logf("todos os dispositivos lancados; Ctrl+C para encerrar")
	<-ctx.Done()
	logf("encerrando...")
	stop()

	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		logf("timeout no shutdown; saindo")
	}
	logf("final: msgs=%d cmds=%d reconexoes=%d erros_dial=%d erros_write=%d",
		stats.msgsSent, stats.cmdsRecv, stats.disconnects, stats.dialErrors, stats.writeErrors)
}
