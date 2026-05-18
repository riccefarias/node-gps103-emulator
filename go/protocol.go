package main

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// LatLng é um ponto geográfico em graus decimais.
type LatLng struct {
	Lat float64
	Lng float64
}

// decodePolyline decodifica uma polyline codificada (Valhalla usa precisão 6,
// portanto factor = 1e6) numa lista de pontos.
func decodePolyline(encoded string, factor float64) []LatLng {
	var points []LatLng
	index, lat, lng := 0, 0, 0

	readVarint := func() int {
		shift, result := 0, 0
		for index < len(encoded) {
			b := int(encoded[index]) - 63
			index++
			result |= (b & 0x1f) << shift
			shift += 5
			if b < 0x20 {
				break
			}
		}
		if result&1 != 0 {
			return ^(result >> 1)
		}
		return result >> 1
	}

	for index < len(encoded) {
		lat += readVarint()
		lng += readVarint()
		points = append(points, LatLng{
			Lat: float64(lat) / factor,
			Lng: float64(lng) / factor,
		})
	}
	return points
}

// angle360 retorna o curso (bearing) de (cx,cy) para (ex,ey) em graus [0,360).
func angle360(cx, cy, ex, ey float64) float64 {
	theta := math.Atan2(ey-cy, ex-cx) * 180 / math.Pi
	if theta < 0 {
		theta += 360
	}
	return theta
}

// formatCoordinate converte um valor decimal de grau no formato NMEA ddmm.mmmm
// usado pelo protocolo GPS103 (replica src/services/tcpService.js).
func formatCoordinate(value float64) string {
	abs := math.Abs(value)
	deg := math.Floor(abs)
	min := (abs - deg) * 60
	return fmt.Sprintf("%d%07.4f", int(deg), min)
}

// buildPosition monta uma mensagem de posição GPS103.
// event é "tracker" para reportes normais, ou "jt"/"kt" para eventos.
func buildPosition(imei, event string, p LatLng, speed int, course float64, ignition bool) string {
	now := time.Now().UTC()
	date := now.Format("060102")
	clock := now.Format("150405")

	lat := formatCoordinate(p.Lat)
	lng := formatCoordinate(p.Lng)
	sn := "S"
	if p.Lat > 0 {
		sn = "N"
	}
	ew := "W"
	if p.Lng > 0 {
		ew = "E"
	}
	ign := 0
	if ignition {
		ign = 1
	}

	return fmt.Sprintf(
		"imei:%s,%s,%s%s,0000000,F,%s.00,A,%s,%s,%s,%s,%d,%.0f,0,%d;",
		imei, event, date, clock, clock, lat, sn, lng, ew, speed, course, ign,
	)
}

// buildLogin monta a mensagem de login do protocolo GPS103.
func buildLogin(imei string) string {
	return fmt.Sprintf("##,imei:%s,A;", imei)
}

// parseCommand extrai o caractere de comando de uma string "**,imei:...,X".
// Retorna "" se não for um comando reconhecido.
func parseCommand(s string) string {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "**") {
		return ""
	}
	parts := strings.Split(s, ",")
	if len(parts) < 3 {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(parts[2]), ";")
}
