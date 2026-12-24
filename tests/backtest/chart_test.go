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
		{"ninguna distancia es de la temporalidad (2D como 1D)", barsWithSteps(start, 2*day, 2*day, 2*day), day, true, "BTCHRE015"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := backtest.ValidateChartTimeframe(tt.bars, tt.timeframe, tt.allowGaps)
			testutil.RequireTrackingCode(t, err, tt.want)
		})
	}
}

// barsAt velas en las fechas dadas
func barsAt(times ...time.Time) []backtest.Bar {
	bars := make([]backtest.Bar, len(times))
	for i, at := range times {
		bars[i] = backtest.Bar{Time: at, Open: 1, High: 1, Low: 1, Close: 1}
	}
	return bars
}

// stockFourHourBars velas de 4 horas de una accion de EEUU: 2 por dia habil (09:30 y 13:30 ET) durante weeks semanas
func stockFourHourBars(monday time.Time, weeks int) []backtest.Bar {
	times := []time.Time{}
	for week := 0; week < weeks; week++ {
		for weekday := 0; weekday < 5; weekday++ {
			open := monday.AddDate(0, 0, week*7+weekday)
			times = append(times, open, open.Add(4*time.Hour))
		}
	}
	return barsAt(times...)
}

// stockDailyBars velas diarias de lunes a viernes durante weeks semanas
func stockDailyBars(monday time.Time, weeks int) []backtest.Bar {
	times := []time.Time{}
	for week := 0; week < weeks; week++ {
		for weekday := 0; weekday < 5; weekday++ {
			times = append(times, monday.AddDate(0, 0, week*7+weekday))
		}
	}
	return barsAt(times...)
}

// utcAt fecha a las 14:30 UTC (09:30 ET en invierno)
func utcAt(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 14, 30, 0, 0, time.UTC)
}

func TestValidateChartTimeframeSessions(t *testing.T) {
	t.Parallel()

	fourHours := 4 * time.Hour
	day := 24 * time.Hour
	week := 7 * day
	month := 30 * day
	monday := utcAt(2026, time.January, 5)

	t.Run("accion en 4 horas: la mitad de los pasos son huecos de sesion", func(t *testing.T) {
		t.Parallel()
		bars := stockFourHourBars(monday, 4)
		gaps, err := backtest.ValidateChartTimeframe(bars, fourHours, true)
		testutil.RequireEmptyError(t, err)
		// 4 semanas: 20 noches entre semana menos la ultima + 3 fines de semana = 19 huecos de 39 pasos
		if len(gaps) != 19 {
			t.Fatalf("huecos = %d, se esperaban 19", len(gaps))
		}
		for _, gap := range gaps {
			hours := gap.To.Sub(gap.From)
			wantMissing := 4
			if hours == 68*time.Hour {
				wantMissing = 16
			}
			if gap.MissingBars != wantMissing {
				t.Errorf("hueco %s - %s: MissingBars = %d, se esperaba %d", gap.From, gap.To, gap.MissingBars, wantMissing)
			}
		}
	})

	t.Run("semanal con lunes feriado: pasos de 8 y 6 dias no son huecos", func(t *testing.T) {
		t.Parallel()
		// MLK 2000-01-17: la vela de esa semana es el martes 18
		bars := barsAt(utcAt(2000, time.January, 3), utcAt(2000, time.January, 10), utcAt(2000, time.January, 18), utcAt(2000, time.January, 24), utcAt(2000, time.January, 31))
		gaps, err := backtest.ValidateChartTimeframe(bars, week, true)
		testutil.RequireEmptyError(t, err)
		if len(gaps) != 0 {
			t.Errorf("huecos = %+v, no se esperaban", gaps)
		}
	})

	t.Run("semanal: una semana sin velas sigue siendo un hueco", func(t *testing.T) {
		t.Parallel()
		bars := barsAt(utcAt(2000, time.January, 3), utcAt(2000, time.January, 10), utcAt(2000, time.January, 24), utcAt(2000, time.January, 31), utcAt(2000, time.February, 7))
		gaps, err := backtest.ValidateChartTimeframe(bars, week, true)
		testutil.RequireEmptyError(t, err)
		if len(gaps) != 1 || gaps[0].MissingBars != 1 {
			t.Errorf("huecos = %+v, se esperaba uno de 1 vela", gaps)
		}
	})

	t.Run("mensual con inicios corridos por feriados", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			bars []backtest.Bar
		}{
			// EEUU: dic 1 2015 -> ene 4 2016 (1 de enero viernes) son 34 dias, sep 4 2018 -> oct 1 son 27
			{"EEUU", barsAt(utcAt(2015, time.December, 1), utcAt(2016, time.January, 4), utcAt(2016, time.February, 1))},
			{"EEUU septiembre corto", barsAt(utcAt(2018, time.August, 1), utcAt(2018, time.September, 4), utcAt(2018, time.October, 1))},
			// Shanghai cierra la semana dorada: sep 1 2023 -> oct 9 son 38 dias y oct 9 -> nov 1 son 23
			{"semana dorada", barsAt(utcAt(2023, time.September, 1), utcAt(2023, time.October, 9), utcAt(2023, time.November, 1))},
		}
		for _, tt := range tests {
			gaps, err := backtest.ValidateChartTimeframe(tt.bars, month, true)
			testutil.RequireEmptyError(t, err)
			if len(gaps) != 0 {
				t.Errorf("%s: huecos = %+v, no se esperaban", tt.name, gaps)
			}
		}
	})

	t.Run("mensual: un mes sin velas sigue siendo un hueco", func(t *testing.T) {
		t.Parallel()
		bars := barsAt(utcAt(2024, time.January, 2), utcAt(2024, time.March, 1), utcAt(2024, time.April, 1), utcAt(2024, time.May, 1))
		gaps, err := backtest.ValidateChartTimeframe(bars, month, true)
		testutil.RequireEmptyError(t, err)
		if len(gaps) != 1 || gaps[0].MissingBars != 1 {
			t.Errorf("huecos = %+v, se esperaba uno de 1 vela", gaps)
		}
	})

	tests := []struct {
		name      string
		bars      []backtest.Bar
		timeframe time.Duration
		allowGaps bool
		want      string
	}{
		{"accion en 4 horas sin allowSessionGaps", stockFourHourBars(monday, 4), fourHours, false, "BTCHRE014"},
		{"diaria como 4 horas", stockDailyBars(monday, 4), fourHours, true, "BTCHRE015"},
		{"4 horas como 2 horas", stockFourHourBars(monday, 4), 2 * time.Hour, true, "BTCHRE015"},
		{"semanal con lunes feriado sin allowSessionGaps", barsAt(utcAt(2000, time.January, 18), utcAt(2000, time.January, 24), utcAt(2000, time.January, 31)), week, false, "BTCHRE013"},
		{"semanal con martes de inicio sin allowSessionGaps", barsAt(utcAt(2000, time.January, 10), utcAt(2000, time.January, 18), utcAt(2000, time.January, 24)), week, false, "BTCHRE014"},
		{"diaria como semanal", stockDailyBars(monday, 4), week, true, "BTCHRE013"},
		{"diaria como semanal sin allowSessionGaps", stockDailyBars(monday, 4), week, false, "BTCHRE013"},
		{"semanal como mensual", barsAt(utcAt(2026, time.January, 5), utcAt(2026, time.January, 12), utcAt(2026, time.January, 19)), month, true, "BTCHRE013"},
		{"mensual de 34 dias sin allowSessionGaps", barsAt(utcAt(2015, time.December, 1), utcAt(2016, time.January, 4), utcAt(2016, time.February, 1)), month, false, "BTCHRE014"},
		{"mensual de 23 dias sin allowSessionGaps", barsAt(utcAt(2023, time.October, 9), utcAt(2023, time.November, 1), utcAt(2023, time.December, 1)), month, false, "BTCHRE013"},
		{"diaria: el limite inferior no se relaja", barsWithSteps(monday, day, day-2*time.Hour, day), day, true, "BTCHRE013"},
		{"intradia: el limite inferior no se relaja", barsWithSteps(monday, fourHours, 3*time.Hour, fourHours), fourHours, true, "BTCHRE013"},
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
