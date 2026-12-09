package providers_test

import (
	"encoding/json"
	"testing"
	"time"

	"c_trd/providers"
	"c_trd/tests/testutil"
)

const week = 7 * 24 * time.Hour

// El archivo vence un periodo mas este margen despues de subirse (googleTrendsFileStaleMargin)
const staleMargin = 24 * time.Hour

// fileResponse arma la respuesta de la ruta local /operation/google_trends/series con los valores dados
func fileResponse(t *testing.T, uploadedAt time.Time, period time.Duration, values ...float64) []byte {
	t.Helper()

	points := make([]providers.GoogleTrendsFilePoint, len(values))
	for i, value := range values {
		points[i] = providers.GoogleTrendsFilePoint{Date: uploadedAt.Add(-period * time.Duration(len(values)-i)), Value: value}
	}

	body, err := json.Marshal(struct {
		Status string                           `json:"status"`
		Data   providers.GoogleTrendsFileSeries `json:"data"`
	}{
		Status: "SUCCESS",
		Data: providers.GoogleTrendsFileSeries{
			IDAsset:       "asset",
			Keyword:       "bitcoin",
			UploadedAt:    uploadedAt,
			PeriodSeconds: int64(period / time.Second),
			Points:        points,
		},
	})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return body
}

// Las zonas y los nuevos maximos/minimos se prueban con los callbacks del CSV porque reciben la serie directa
func TestGoogleTrendsFileCallbacks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		callback providers.CallbackFunc
		values   []float64
		want     bool
	}{
		{"alta: ultimo en el 10% superior", providers.GoogleTrendsFileHighCallback, []float64{0, 100, 95}, true},
		{"alta: justo en el umbral", providers.GoogleTrendsFileHighCallback, []float64{0, 100, 90}, true},
		{"alta: debajo del umbral", providers.GoogleTrendsFileHighCallback, []float64{0, 100, 89}, false},
		{"alta: serie plana", providers.GoogleTrendsFileHighCallback, []float64{50, 50, 50}, false},
		{"baja: ultimo en el 10% inferior", providers.GoogleTrendsFileLowCallback, []float64{0, 100, 5}, true},
		{"baja: justo en el umbral", providers.GoogleTrendsFileLowCallback, []float64{0, 100, 10}, true},
		{"baja: encima del umbral", providers.GoogleTrendsFileLowCallback, []float64{0, 100, 11}, false},
		{"baja: serie plana", providers.GoogleTrendsFileLowCallback, []float64{50, 50, 50}, false},
		{"nuevo maximo", providers.GoogleTrendsFileNewMaxCallback, []float64{1, 5, 6}, true},
		{"igualar el maximo no es nuevo maximo", providers.GoogleTrendsFileNewMaxCallback, []float64{1, 5, 5}, false},
		{"nuevo minimo", providers.GoogleTrendsFileNewMinCallback, []float64{5, 3, 2}, true},
		{"igualar el minimo no es nuevo minimo", providers.GoogleTrendsFileNewMinCallback, []float64{5, 3, 3}, false},
	}

	now := time.Now().UTC()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			result, err := tt.callback(fileResponse(t, now, week, tt.values...), nil)

			testutil.RequireEmptyError(t, err)
			if result.Accepted != tt.want {
				t.Errorf("valores %v: accepted = %v, se esperaba %v", tt.values, result.Accepted, tt.want)
			}

			// El valor es el ultimo periodo y su fecha el cierre del periodo: fileResponse pone el ultimo punto un periodo
			// antes de subirlo, asi que cierra justo al subirlo
			lastValue := tt.values[len(tt.values)-1]
			if result.Value != lastValue {
				t.Errorf("value = %v, se esperaba %v", result.Value, lastValue)
			}
			requireAsOf(t, result.AsOf, now)
		})
	}
}

func TestGoogleTrendsFileCallbacks_Errors(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	staleUpload := now.Add(-week - staleMargin - time.Hour)

	tests := []struct {
		name         string
		body         []byte
		wantTracking string
	}{
		{"JSON invalido", []byte(`{`), "PCGTFE001"},
		{"menos de 2 puntos", fileResponse(t, now, week, 10), "PCGTFE002"},
		{"archivo desactualizado", fileResponse(t, staleUpload, week, 10, 20, 30), "PCGTFE003"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			result, err := providers.GoogleTrendsFileHighCallback(tt.body, nil)

			testutil.RequireTrackingCode(t, err, tt.wantTracking)
			requireEmptyResult(t, result)
		})
	}
}

// Google rotula cada punto con el inicio del periodo; las observaciones se fechan al cierre: la fecha del siguiente punto
// y, para el ultimo, un periodo despues (en meses calendario si la serie es mensual)
func TestExtractGoogleTrendsFileHistory_PeriodEnds(t *testing.T) {
	t.Parallel()

	day := func(year int, month time.Month, d int) time.Time {
		return time.Date(year, month, d, 0, 0, 0, 0, time.UTC)
	}

	tests := []struct {
		name   string
		period time.Duration
		dates  []time.Time
		want   []time.Time
	}{
		{
			name:   "mensual: el ultimo mes cierra el mes siguiente aunque febrero dure 28 dias",
			period: 28 * 24 * time.Hour,
			dates:  []time.Time{day(2026, 1, 1), day(2026, 2, 1), day(2026, 3, 1)},
			want:   []time.Time{day(2026, 2, 1), day(2026, 3, 1), day(2026, 4, 1)},
		},
		{
			name:   "mensual: noviembre cierra el 1 de diciembre",
			period: 31 * 24 * time.Hour,
			dates:  []time.Time{day(2026, 10, 1), day(2026, 11, 1)},
			want:   []time.Time{day(2026, 11, 1), day(2026, 12, 1)},
		},
		{
			name:   "semanal: el ultimo punto cierra una semana despues",
			period: week,
			dates:  []time.Time{day(2026, 11, 15), day(2026, 11, 22), day(2026, 11, 29)},
			want:   []time.Time{day(2026, 11, 22), day(2026, 11, 29), day(2026, 12, 6)},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			points := make([]providers.GoogleTrendsFilePoint, len(tt.dates))
			for i, date := range tt.dates {
				points[i] = providers.GoogleTrendsFilePoint{Date: date, Value: float64(i + 1)}
			}
			body := seriesFileResponse(t, providers.GoogleTrendsFileSeries{UploadedAt: tt.want[len(tt.want)-1], PeriodSeconds: int64(tt.period / time.Second), Points: points})

			series, err := providers.ExtractGoogleTrendsFileHistory(body)

			testutil.RequireEmptyError(t, err)
			if len(series) != len(tt.want) {
				t.Fatalf("serie con %d puntos, se esperaban %d", len(series), len(tt.want))
			}
			for i, observation := range series {
				if !observation.At.Equal(tt.want[i]) || observation.Value != float64(i+1) {
					t.Errorf("punto %d = %s %v, se esperaba %s %v", i, observation.At.Format(time.RFC3339), observation.Value, tt.want[i].Format(time.RFC3339), float64(i+1))
				}
			}
		})
	}
}

// seriesFileResponse arma la respuesta de la ruta local /operation/google_trends/series con la serie dada
func seriesFileResponse(t *testing.T, series providers.GoogleTrendsFileSeries) []byte {
	t.Helper()

	body, err := json.Marshal(struct {
		Status string                           `json:"status"`
		Data   providers.GoogleTrendsFileSeries `json:"data"`
	}{Status: "SUCCESS", Data: series})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return body
}
