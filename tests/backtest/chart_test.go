package backtest_test

import (
	"strings"
	"testing"
	"time"

	"c_trd/backtest"
	"c_trd/models"
	"c_trd/tests/testutil"
)

// Export de TradingView con BOM, Volume (uno vacio) y columnas de indicadores que se ignoran (4 horas)
const chartCSV = "\ufefftime,open,high,low,close,Volume,RSI,Plot\n" +
	"1700000000,100,105,95,102,1000,NaN,1\n" +
	"1700014400,102,108,101,107,1200.5,61,0\n" +
	"1700028800,107,109,104,105,,58,0\n"

func TestParseChartCSV(t *testing.T) {
	t.Parallel()

	bars, err := backtest.ParseChartCSV([]byte(chartCSV))
	testutil.RequireEmptyError(t, err)

	if len(bars) != 3 {
		t.Fatalf("velas = %d, se esperaban 3", len(bars))
	}
	if got := bars[1]; got.Time != time.Unix(1700014400, 0).UTC() || got.Open != 102 || got.High != 108 || got.Low != 101 || got.Close != 107 || got.Volume != 1200.5 {
		t.Errorf("vela 1 = %+v", got)
	}
	if bars[2].Volume != 0 {
		t.Errorf("volumen vacio = %v, se esperaba 0", bars[2].Volume)
	}

	withoutVolume, err := backtest.ParseChartCSV([]byte("time,open,high,low,close\n1,1,1,1,1\n2,1,1,1,1\n3,1,1,1,1\n"))
	testutil.RequireEmptyError(t, err)
	if len(withoutVolume) != 3 || withoutVolume[0].Volume != 0 {
		t.Errorf("velas sin Volume = %+v", withoutVolume)
	}
}

func TestParseChartCSVErrors(t *testing.T) {
	t.Parallel()

	header := "time,open,high,low,close,Volume\n"
	row1 := "1700000000,100,105,95,102,10\n"
	row2 := "1700003600,102,108,101,107,10\n"

	tests := []struct {
		name string
		csv  string
		want string
	}{
		{"columnas de distinto largo", header + row1 + row2 + "1700007200,1,2\n", "BTCHRE001"},
		{"muy pocas velas", header + row1 + row2, "BTCHRE002"},
		{"velas desordenadas", header + row2 + row1 + "1700007200,107,109,104,105,10\n", "BTCHRE003"},
		{"velas repetidas", header + row1 + row1 + row2, "BTCHRE003"},
		{"columna repetida", "time,open,high,low,close,Close\n", "BTCHRE004"},
		{"falta close", "time,open,high,low,Volume\n", "BTCHRE005"},
		{"time en formato ISO", header + "2023-11-14T22:13:20Z,100,105,95,102,10\n" + row1 + row2, "BTCHRE007"},
		{"precio en cero", header + "1699996400,0,105,95,102,10\n" + row1 + row2, "BTCHRE008"},
		{"precio NaN", header + "1699996400,NaN,105,95,102,10\n" + row1 + row2, "BTCHRE008"},
		{"vela incoherente", header + "1699996400,100,99,95,102,10\n" + row1 + row2, "BTCHRE009"},
		{"volumen negativo", header + "1699996400,100,105,95,102,-1\n" + row1 + row2, "BTCHRE018"},
		{"volumen no numerico", header + "1699996400,100,105,95,102,abc\n" + row1 + row2, "BTCHRE018"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// Las filas extra aseguran que el error no sea por falta de velas
			// con el mismo ancho que el encabezado
			content := tt.csv
			if strings.Count(content, "\n") < 4 && tt.want != "BTCHRE002" {
				width := strings.Count(strings.SplitN(content, "\n", 2)[0], ",") + 1
				filler := strings.Repeat(",1", width-5)
				for _, seconds := range []string{"1800000000", "1800003600", "1800007200"} {
					content += seconds + ",1,1,1,1" + filler + "\n"
				}
			}
			_, err := backtest.ParseChartCSV([]byte(content))
			testutil.RequireTrackingCode(t, err, tt.want)
		})
	}
}

// bars velas seguidas desde start con la distancia de cada paso
func barsWithSteps(start time.Time, steps ...time.Duration) []backtest.Bar {
	bars := []backtest.Bar{{Time: start, Open: 1, High: 1, Low: 1, Close: 1}}
	at := start
	for _, step := range steps {
		at = at.Add(step)
		bars = append(bars, backtest.Bar{Time: at, Open: 1, High: 1, Low: 1, Close: 1})
	}
	return bars
}

func TestValidateChartTimeframe(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 3, 6, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	fourHours := 4 * time.Hour

	t.Run("velas exactas sin huecos", func(t *testing.T) {
		t.Parallel()
		gaps, err := backtest.ValidateChartTimeframe(barsWithSteps(start, fourHours, fourHours, fourHours), fourHours, false)
		testutil.RequireEmptyError(t, err)
		if len(gaps) != 0 {
			t.Errorf("huecos = %v, no se esperaban", gaps)
		}
	})

	t.Run("cambio de horario en velas diarias", func(t *testing.T) {
		t.Parallel()
		_, err := backtest.ValidateChartTimeframe(barsWithSteps(start, day, day-time.Hour, day+time.Hour), day, false)
		testutil.RequireEmptyError(t, err)
	})

	t.Run("fin de semana aceptado con allowSessionGaps", func(t *testing.T) {
		t.Parallel()
		gaps, err := backtest.ValidateChartTimeframe(barsWithSteps(start, 3*day, day, day, day, day), day, true)
		testutil.RequireEmptyError(t, err)
		if len(gaps) != 1 || gaps[0].MissingBars != 2 || !gaps[0].From.Equal(start) || !gaps[0].To.Equal(start.Add(3*day)) {
			t.Errorf("huecos = %+v, se esperaba uno de 2 velas", gaps)
		}
	})

	tests := []struct {
		name      string
		bars      []backtest.Bar
		timeframe time.Duration
		allowGaps bool
		want      string
	}{
		{"temporalidad en cero", barsWithSteps(start, day), 0, false, "BTCHRE012"},
		{"velas mas cercanas que la temporalidad", barsWithSteps(start, time.Hour, time.Hour), fourHours, false, "BTCHRE013"},
		{"hueco sin allowSessionGaps", barsWithSteps(start, fourHours, 3*fourHours, fourHours), fourHours, false, "BTCHRE014"},
		{"la mayoria son huecos", barsWithSteps(start, 2*day, 2*day, day), day, true, "BTCHRE015"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := backtest.ValidateChartTimeframe(tt.bars, tt.timeframe, tt.allowGaps)
			testutil.RequireTrackingCode(t, err, tt.want)
		})
	}
}

func TestValidateSignalLevels(t *testing.T) {
	t.Parallel()

	bars := []backtest.Bar{{Close: 100}, {Close: 100}}
	long := []backtest.TriggerSignal{{}, {Active: true, StopLoss: 90, TakeProfit: 110}}
	short := []backtest.TriggerSignal{{}, {Active: true, StopLoss: 110, TakeProfit: 90}}

	testutil.RequireEmptyError(t, backtest.ValidateSignalLevels(bars, long, true))
	testutil.RequireEmptyError(t, backtest.ValidateSignalLevels(bars, short, false))
	testutil.RequireTrackingCode(t, backtest.ValidateSignalLevels(bars, short, true), "BTCHRE017")
	testutil.RequireTrackingCode(t, backtest.ValidateSignalLevels(bars, long, false), "BTCHRE017")
	testutil.RequireTrackingCode(t, backtest.ValidateSignalLevels(bars, long[:1], true), "BTCHRE016")
}

func TestChartBars(t *testing.T) {
	t.Parallel()

	bars, err := backtest.ParseChartCSV([]byte(chartCSV))
	testutil.RequireEmptyError(t, err)

	chartBars := backtest.ChartBars(bars)
	if len(chartBars) != 3 {
		t.Fatalf("velas = %d, se esperaban 3", len(chartBars))
	}
	want := models.BacktestChartBar{Time: 1700014400, Open: 102, High: 108, Low: 101, Close: 107, Volume: 1200.5}
	if chartBars[1] != want {
		t.Errorf("vela 1 = %+v, se esperaba %+v", chartBars[1], want)
	}

	if empty := backtest.ChartBars(nil); empty == nil || len(empty) != 0 {
		t.Errorf("sin velas = %#v, se esperaba [] (el JSON no debe ser null)", empty)
	}
}
