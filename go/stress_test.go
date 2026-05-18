package main

import (
	"bufio"
	"context"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDecodePolyline(t *testing.T) {
	// Exemplo clássico de polyline precisão 5 (factor 1e5).
	pts := decodePolyline("_p~iF~ps|U_ulLnnqC_mqNvxq`@", 1e5)
	want := []LatLng{
		{38.5, -120.2},
		{40.7, -120.95},
		{43.252, -126.453},
	}
	if len(pts) != len(want) {
		t.Fatalf("esperava %d pontos, veio %d", len(want), len(pts))
	}
	for i := range want {
		if math.Abs(pts[i].Lat-want[i].Lat) > 1e-6 || math.Abs(pts[i].Lng-want[i].Lng) > 1e-6 {
			t.Errorf("ponto %d: esperava %v, veio %v", i, want[i], pts[i])
		}
	}
}

func TestFormatCoordinate(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{-23.55, "2333.0000"},
		{46.6, "4636.0000"},
		{-3.1, "306.0000"},
	}
	for _, c := range cases {
		if got := formatCoordinate(c.in); got != c.want {
			t.Errorf("formatCoordinate(%v) = %q, esperava %q", c.in, got, c.want)
		}
	}
}

func TestParseCommand(t *testing.T) {
	cases := map[string]string{
		"**,imei:123,J":  "J",
		"**,imei:123,K;": "K",
		"LOAD":           "",
		"imei:123;":      "",
	}
	for in, want := range cases {
		if got := parseCommand(in); got != want {
			t.Errorf("parseCommand(%q) = %q, esperava %q", in, got, want)
		}
	}
}

func TestBuildPosition(t *testing.T) {
	msg := buildPosition("867111061137921", "tracker", LatLng{-23.5, -46.6}, 42, 90, true)
	if !strings.HasPrefix(msg, "imei:867111061137921,tracker,") {
		t.Errorf("prefixo inesperado: %q", msg)
	}
	if !strings.HasSuffix(msg, ",S,4636.0000,W,42,90,0,1;") {
		t.Errorf("sufixo inesperado: %q", msg)
	}
}

// TestBuildRoutePool valida a geração do pool contra um Valhalla fake.
func TestBuildRoutePool(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"trip":{"legs":[{"shape":"_p~iF~ps|U_ulLnnqC_mqNvxq` + "`" + `@"}]}}`))
	}))
	defer srv.Close()

	pool := buildRoutePool(context.Background(), srv.URL, 5, 4)
	if len(pool) != 5 {
		t.Fatalf("esperava 5 rotas, veio %d", len(pool))
	}
	for i, route := range pool {
		if len(route) < 2 {
			t.Errorf("rota %d com poucos pontos: %d", i, len(route))
		}
	}
}

// TestDeviceIntegration sobe um servidor TCP fake e verifica que um Device
// faz login, recebe LOAD e envia mensagens de posição.
func TestDeviceIntegration(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	gotLogin := make(chan string, 1)
	gotPosition := make(chan string, 1)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)

		// Lê o login (termina em ';').
		login, err := r.ReadString(';')
		if err != nil {
			return
		}
		gotLogin <- login

		if _, err := conn.Write([]byte("LOAD")); err != nil {
			return
		}
		for {
			msg, err := r.ReadString(';')
			if err != nil {
				return
			}
			if strings.Contains(msg, ",tracker,") {
				select {
				case gotPosition <- msg:
				default:
				}
			}
		}
	}()

	cfg := &Config{
		Addr:           ln.Addr().String(),
		Reconnect:      false,
		ReconnectDelay: time.Second,
		LoadTimeout:    2 * time.Second,
		Interval:       50 * time.Millisecond,
		EndPause:       50 * time.Millisecond,
		JitterDeg:      0,
	}
	route := []LatLng{
		{-23.5, -46.6}, {-23.51, -46.61}, {-23.52, -46.62}, {-23.53, -46.63},
	}
	stats := &Stats{}
	dev := newDevice("867111061137921", route, cfg, stats, 1)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go dev.run(ctx)

	select {
	case login := <-gotLogin:
		if !strings.HasPrefix(login, "##,imei:867111061137921,A;") {
			t.Errorf("login inesperado: %q", login)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout esperando login")
	}

	select {
	case msg := <-gotPosition:
		if !strings.HasPrefix(msg, "imei:867111061137921,tracker,") {
			t.Errorf("posicao inesperada: %q", msg)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timeout esperando posicao")
	}
}
