package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"
)

// boundingBoxes replica src/config/config.js: [minLat, minLng, maxLat, maxLng].
var boundingBoxes = [][4]float64{
	{-6.008113207697144, -65.33976311858397, 4.785817506182841, -36.687421712194116},   // Norte/Nordeste BR
	{-32.13726216074262, -62.527263348631585, -29.648691997959236, -52.59562353598728}, // Sul BR/Argentina
}

type valhallaResponse struct {
	Trip struct {
		Legs []struct {
			Shape string `json:"shape"`
		} `json:"legs"`
	} `json:"trip"`
}

// randomCoordinate sorteia um ponto dentro de uma bounding box.
func randomCoordinate(rng *rand.Rand, bbox [4]float64) LatLng {
	return LatLng{
		Lat: rng.Float64()*(bbox[2]-bbox[0]) + bbox[0],
		Lng: rng.Float64()*(bbox[3]-bbox[1]) + bbox[1],
	}
}

// fetchRoute pede uma rota ao Valhalla. Se o roteamento tiver sucesso, os pontos
// estão em vias navegáveis — isso dispensa a verificação via Nominatim.
func fetchRoute(ctx context.Context, client *http.Client, valhallaURL string, start, end LatLng) ([]LatLng, error) {
	payload := fmt.Sprintf(
		`{"locations":[{"lat":%f,"lon":%f},{"lat":%f,"lon":%f}],"costing":"auto","directions_options":{"units":"kilometers"}}`,
		start.Lat, start.Lng, end.Lat, end.Lng,
	)
	reqURL := valhallaURL + "?json=" + url.QueryEscape(payload)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("valhalla status %d", resp.StatusCode)
	}

	var vr valhallaResponse
	if err := json.Unmarshal(body, &vr); err != nil {
		return nil, err
	}
	if len(vr.Trip.Legs) == 0 || vr.Trip.Legs[0].Shape == "" {
		return nil, fmt.Errorf("rota sem shape")
	}

	points := decodePolyline(vr.Trip.Legs[0].Shape, 1e6)
	if len(points) < 2 {
		return nil, fmt.Errorf("rota muito curta")
	}
	return points, nil
}

// buildRoutePool gera size rotas válidas via Valhalla, com até workers
// requisições simultâneas. Retorna assim que size rotas forem coletadas.
func buildRoutePool(ctx context.Context, valhallaURL string, size, workers int) [][]LatLng {
	client := &http.Client{Timeout: 30 * time.Second}

	pool := make([][]LatLng, 0, size)
	var mu sync.Mutex
	var collected, attempts int64

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(seed int64) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(seed))
			for {
				if ctx.Err() != nil {
					return
				}
				mu.Lock()
				done := len(pool) >= size
				mu.Unlock()
				if done {
					return
				}

				atomic.AddInt64(&attempts, 1)
				bbox := boundingBoxes[rng.Intn(len(boundingBoxes))]
				start := randomCoordinate(rng, bbox)
				end := randomCoordinate(rng, bbox)

				route, err := fetchRoute(ctx, client, valhallaURL, start, end)
				if err != nil {
					continue
				}

				mu.Lock()
				if len(pool) < size {
					pool = append(pool, route)
					atomic.StoreInt64(&collected, int64(len(pool)))
					if len(pool) >= size {
						cancel()
					}
				}
				mu.Unlock()
			}
		}(time.Now().UnixNano() + int64(w)*7919)
	}

	// Reporta progresso enquanto as rotas são geradas.
	progressDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-progressDone:
				return
			case <-ticker.C:
				logf("pool de rotas: %d/%d (%d tentativas)",
					atomic.LoadInt64(&collected), size, atomic.LoadInt64(&attempts))
			}
		}
	}()

	wg.Wait()
	close(progressDone)
	return pool
}
