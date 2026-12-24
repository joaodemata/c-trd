package backtest

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
)

// Lectura y validacion del CSV "Export chart data" de TradingView: solo las velas. Columnas: time (unix en segundos,
// UTC), open, high, low, close y opcionalmente Volume. Las demas columnas (indicadores del grafico) se ignoran: las
// señales de cada trigger salen de ejecutar su pine_code sobre estas velas (pine.go). Los nombres de columna se
// comparan sin distinguir mayusculas

// Minimo de velas de un CSV
const chartMinBars = 3

// Maximo de problemas que se listan en un error, el resto solo se cuenta
const chartMaxListedProblems = 5

// Bar vela del CSV. Time es la apertura en UTC. Volume es 0 si el CSV no lo trae
type Bar struct {
	Time   time.Time
	Open   float64
	High   float64
	Low    float64
	Close  float64
	Volume float64
}

// chartColumns indice de cada columna del CSV, volume -1 si no viene
type chartColumns struct {
	time   int
	open   int
	high   int
	low    int
	close  int
	volume int
}

// ParseChartCSV lee las velas del CSV: valida las columnas y que las velas sean coherentes y esten ordenadas sin
// repetirse
func ParseChartCSV(content []byte) ([]Bar, *cmm.ErrorHandler) {
	reader := csv.NewReader(bytes.NewReader(content))
	reader.TrimLeadingSpace = true
	records, err := reader.ReadAll()
	if err != nil {
		return nil, cmm.NewErrorHandler(err, fmt.Sprintf("El CSV no se puede leer: %v", err), cmm.LevelError, "BTCHRE001")
	}
	if len(records)-1 < chartMinBars {
		return nil, cmm.NewErrorHandler(fmt.Errorf("rows %d", len(records)-1), fmt.Sprintf("El CSV debe tener al menos %d velas", chartMinBars), cmm.LevelError, "BTCHRE002")
	}

	columns, errHeader := parseChartHeader(records[0])
	if !errHeader.IsEmtpy() {
		return nil, errHeader
	}

	bars := make([]Bar, 0, len(records)-1)
	for index, record := range records[1:] {
		line := index + 2
		bar, errBar := parseChartBar(record, columns, line)
		if !errBar.IsEmtpy() {
			return nil, errBar
		}

		previous := len(bars) - 1
		if previous >= 0 && !bar.Time.After(bars[previous].Time) {
			return nil, cmm.NewErrorHandler(fmt.Errorf("line %d time %s", line, bar.Time.Format(time.RFC3339)), fmt.Sprintf("Linea %d: las velas deben estar ordenadas por fecha sin repetirse (%s)", line, bar.Time.Format(time.RFC3339)), cmm.LevelError, "BTCHRE003")
		}
		bars = append(bars, bar)
	}

	return bars, cmm.NewEmptyErrorHandler()
}

// parseChartHeader ubica las columnas. Exige time, open, high, low y close sin repetirse; Volume es opcional
func parseChartHeader(header []string) (chartColumns, *cmm.ErrorHandler) {
	columns := chartColumns{time: -1, open: -1, high: -1, low: -1, close: -1, volume: -1}
	known := map[string]*int{"TIME": &columns.time, "OPEN": &columns.open, "HIGH": &columns.high, "LOW": &columns.low, "CLOSE": &columns.close, "VOLUME": &columns.volume}

	for index, raw := range header {
		name := strings.ToUpper(strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff")))
		position, isKnown := known[name]
		if !isKnown {
			continue
		}
		if *position >= 0 {
			return columns, cmm.NewErrorHandler(fmt.Errorf("column %q", name), fmt.Sprintf("La columna %s esta repetida", name), cmm.LevelError, "BTCHRE004")
		}
		*position = index
	}

	missing := []string{}
	required := []struct {
		name  string
		index int
	}{{"time", columns.time}, {"open", columns.open}, {"high", columns.high}, {"low", columns.low}, {"close", columns.close}}
	for _, column := range required {
		if column.index < 0 {
			missing = append(missing, column.name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return columns, cmm.NewErrorHandler(fmt.Errorf("missing %v", missing), "Faltan columnas en el CSV: "+strings.Join(missing, ", "), cmm.LevelError, "BTCHRE005")
	}

	return columns, cmm.NewEmptyErrorHandler()
}

// parseChartBar lee la vela de una fila: time en segundos unix, precios positivos y coherentes (low <= open, close <=
// high) y el volumen, si viene, vacio o un numero no negativo
func parseChartBar(record []string, columns chartColumns, line int) (Bar, *cmm.ErrorHandler) {
	seconds, err := strconv.ParseInt(strings.TrimSpace(record[columns.time]), 10, 64)
	if err != nil {
		return Bar{}, cmm.NewErrorHandler(err, fmt.Sprintf("Linea %d: time debe ser un timestamp UNIX en segundos (exporta con el formato de tiempo UNIX)", line), cmm.LevelError, "BTCHRE007")
	}

	prices := [4]float64{}
	for i, index := range []int{columns.open, columns.high, columns.low, columns.close} {
		price, errPrice := strconv.ParseFloat(strings.TrimSpace(record[index]), 64)
		if errPrice != nil || math.IsNaN(price) || math.IsInf(price, 0) || price <= 0 {
			return Bar{}, cmm.NewErrorHandler(fmt.Errorf("line %d value %q", line, record[index]), fmt.Sprintf("Linea %d: los precios deben ser numeros mayores a 0 (%q)", line, record[index]), cmm.LevelError, "BTCHRE008")
		}
		prices[i] = price
	}

	bar := Bar{Time: time.Unix(seconds, 0).UTC(), Open: prices[0], High: prices[1], Low: prices[2], Close: prices[3]}
	isCoherent := bar.Low <= bar.Open && bar.Low <= bar.Close && bar.High >= bar.Open && bar.High >= bar.Close
	if !isCoherent {
		return Bar{}, cmm.NewErrorHandler(fmt.Errorf("line %d bar %+v", line, bar), fmt.Sprintf("Linea %d: la vela no es coherente, low debe ser el minimo y high el maximo", line), cmm.LevelError, "BTCHRE009")
	}

	volume, errVolume := parseChartVolume(record, columns.volume, line)
	if !errVolume.IsEmtpy() {
		return Bar{}, errVolume
	}
	bar.Volume = volume

	return bar, cmm.NewEmptyErrorHandler()
}

// parseChartVolume volumen de la fila: 0 si el CSV no tiene la columna o viene vacio o NaN (el activo no reporta volumen)
func parseChartVolume(record []string, index int, line int) (float64, *cmm.ErrorHandler) {
	if index < 0 {
		return 0, cmm.NewEmptyErrorHandler()
	}

	raw := strings.TrimSpace(record[index])
	if raw == "" || strings.EqualFold(raw, "nan") {
		return 0, cmm.NewEmptyErrorHandler()
	}

	volume, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsInf(volume, 0) || volume < 0 {
		return 0, cmm.NewErrorHandler(fmt.Errorf("line %d value %q", line, raw), fmt.Sprintf("Linea %d: Volume debe ser un numero mayor o igual a 0 (%q)", line, raw), cmm.LevelError, "BTCHRE018")
	}
	return volume, cmm.NewEmptyErrorHandler()
}

// ChartBars velas para el grafico del frontend, en el mismo orden. Nunca nil
func ChartBars(bars []Bar) []models.BacktestChartBar {
	chartBars := make([]models.BacktestChartBar, len(bars))
	for i, bar := range bars {
		chartBars[i] = models.BacktestChartBar{Time: bar.Time.Unix(), Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close, Volume: bar.Volume}
	}
	return chartBars
}

// ValidateChartTimeframe valida que la distancia entre velas sea la de la temporalidad. Tolera 1 hora en temporalidades
// de un dia o mas (cambio de horario) y 3 dias en la mensual (meses de 28 a 31 dias). Una distancia mayor es un hueco:
// sin allowSessionGaps es un error y con allowSessionGaps se retorna en la lista. Si mas de la mitad de las distancias
// son huecos la temporalidad no es la del CSV
func ValidateChartTimeframe(bars []Bar, timeframe time.Duration, allowSessionGaps bool) ([]models.BacktestGap, *cmm.ErrorHandler) {
	gaps := []models.BacktestGap{}
	if timeframe <= 0 {
		return gaps, cmm.NewErrorHandler(fmt.Errorf("timeframe %s", timeframe), "La temporalidad debe ser mayor a 0", cmm.LevelError, "BTCHRE012")
	}

	tolerance := timeframeTolerance(timeframe)
	for i := 1; i < len(bars); i++ {
		step := bars[i].Time.Sub(bars[i-1].Time)
		if step < timeframe-tolerance {
			return gaps, cmm.NewErrorHandler(fmt.Errorf("step %s timeframe %s at %s", step, timeframe, bars[i].Time.Format(time.RFC3339)), fmt.Sprintf("Hay velas a %s de distancia (%s), la temporalidad del trigger es %s", step, bars[i].Time.Format(time.RFC3339), timeframe), cmm.LevelError, "BTCHRE013")
		}
		if step <= timeframe+tolerance {
			continue
		}

		missing := int(math.Round(float64(step)/float64(timeframe))) - 1
		gap := models.BacktestGap{From: bars[i-1].Time, To: bars[i].Time, MissingBars: max(missing, 1)}
		if !allowSessionGaps {
			return gaps, cmm.NewErrorHandler(fmt.Errorf("gap %s - %s", gap.From.Format(time.RFC3339), gap.To.Format(time.RFC3339)), fmt.Sprintf("Faltan velas entre %s y %s. Si el mercado tiene sesiones (acciones), sube el CSV con allowSessionGaps", gap.From.Format(time.RFC3339), gap.To.Format(time.RFC3339)), cmm.LevelError, "BTCHRE014")
		}
		gaps = append(gaps, gap)
	}

	steps := len(bars) - 1
	if steps > 0 && len(gaps)*2 > steps {
		return gaps, cmm.NewErrorHandler(fmt.Errorf("gaps %d steps %d", len(gaps), steps), fmt.Sprintf("%d de %d distancias entre velas son huecos: la temporalidad del CSV no es %s", len(gaps), steps, timeframe), cmm.LevelError, "BTCHRE015")
	}

	return gaps, cmm.NewEmptyErrorHandler()
}

// timeframeTolerance margen de la distancia entre velas segun la temporalidad
func timeframeTolerance(timeframe time.Duration) time.Duration {
	if timeframe >= 28*24*time.Hour {
		return 3 * 24 * time.Hour
	}
	if timeframe >= 24*time.Hour {
		return time.Hour
	}
	return 0
}

// ValidateSignalLevels valida que en cada vela con señal el stop loss y el take profit esten del lado correcto del
// cierre segun la accion: compra SL < close < TP y venta TP < close < SL
func ValidateSignalLevels(bars []Bar, signals []TriggerSignal, isLong bool) *cmm.ErrorHandler {
	if len(bars) != len(signals) {
		return cmm.NewErrorHandler(fmt.Errorf("bars %d signals %d", len(bars), len(signals)), "Las señales no corresponden a las velas", cmm.LevelFatal, "BTCHRE016")
	}

	problems := []string{}
	count := 0
	for i, signal := range signals {
		if !signal.Active {
			continue
		}

		closePrice := bars[i].Close
		isValid := signal.StopLoss < closePrice && closePrice < signal.TakeProfit
		if !isLong {
			isValid = signal.TakeProfit < closePrice && closePrice < signal.StopLoss
		}
		if isValid {
			continue
		}

		count++
		if len(problems) < chartMaxListedProblems {
			problems = append(problems, fmt.Sprintf("%s (close %v, SL %v, TP %v)", bars[i].Time.Format(time.RFC3339), closePrice, signal.StopLoss, signal.TakeProfit))
		}
	}

	if count > 0 {
		side := "compra: SL < close < TP"
		if !isLong {
			side = "venta: TP < close < SL"
		}
		return cmm.NewErrorHandler(fmt.Errorf("%d invalid signals", count), fmt.Sprintf("%d señales con stop loss o take profit del lado equivocado (%s): %s", count, side, strings.Join(problems, "; ")), cmm.LevelError, "BTCHRE017")
	}

	return cmm.NewEmptyErrorHandler()
}
