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

// Con allowSessionGaps al menos 1 de cada chartMinOnTimeframeShare distancias entre velas debe ser de la temporalidad.
// Una accion en 4 horas es el peor caso real: la sesion de 6.5h deja 2 velas por dia (09:30 y 13:30 ET), un paso de 4h
// y un hueco nocturno o de fin de semana, asi que la mitad de los pasos son de la temporalidad (los feriados no lo
// bajan porque cada dia aporta un paso de 4h y un hueco; solo los dias de cierre temprano, ~3 al año). Un CSV de una
// temporalidad mayor subido con una menor (ej: 1D como 4H) no tiene ningun paso de la temporalidad. 1/3 deja margen a
// ambos lados: a dias de media sesion y mercados con pausa al mediodia, y a un CSV mal etiquetado
const chartMinOnTimeframeShare = 3

// ValidateChartTimeframe valida que la distancia entre velas sea la de la temporalidad, dentro de los limites de
// timeframeBounds. Una distancia menor al limite inferior es un error (BTCHRE013). Una mayor al limite superior es un
// hueco: sin allowSessionGaps es un error (BTCHRE014) y con allowSessionGaps se retorna en la lista con las velas que
// faltan (siempre 1 o mas). Con allowSessionGaps, si menos de 1 de cada chartMinOnTimeframeShare distancias esta dentro
// de los limites, la temporalidad no es la del CSV (BTCHRE015); sin allowSessionGaps nunca llega ahi porque el primer
// hueco ya es un error
func ValidateChartTimeframe(bars []Bar, timeframe time.Duration, allowSessionGaps bool) ([]models.BacktestGap, *cmm.ErrorHandler) {
	gaps := []models.BacktestGap{}
	if timeframe <= 0 {
		return gaps, cmm.NewErrorHandler(fmt.Errorf("timeframe %s", timeframe), "La temporalidad debe ser mayor a 0", cmm.LevelError, "BTCHRE012")
	}

	lower, upper := timeframeBounds(timeframe, allowSessionGaps)
	onTimeframe := 0
	for i := 1; i < len(bars); i++ {
		step := bars[i].Time.Sub(bars[i-1].Time)
		if step < lower {
			return gaps, cmm.NewErrorHandler(fmt.Errorf("step %s timeframe %s at %s", step, timeframe, bars[i].Time.Format(time.RFC3339)), fmt.Sprintf("Hay velas a %s de distancia (%s), la temporalidad del trigger es %s", step, bars[i].Time.Format(time.RFC3339), timeframe), cmm.LevelError, "BTCHRE013")
		}
		if step <= upper {
			onTimeframe++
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
	if steps > 0 && onTimeframe*chartMinOnTimeframeShare < steps {
		return gaps, cmm.NewErrorHandler(fmt.Errorf("on timeframe %d steps %d gaps %d", onTimeframe, steps, len(gaps)), fmt.Sprintf("Solo %d de %d distancias entre velas son de %s (%d huecos): la temporalidad del CSV no es %s", onTimeframe, steps, timeframe, len(gaps), timeframe), cmm.LevelError, "BTCHRE015")
	}

	return gaps, cmm.NewEmptyErrorHandler()
}

// timeframeBounds distancia minima y maxima entre dos velas seguidas que no son un hueco. Por defecto es la
// temporalidad +- timeframeTolerance. Con allowSessionGaps, la semanal y la mensual se fechan en el primer dia habil
// del periodo, y un feriado o fin de semana al inicio lo corre:
//   - Semanal +- 3 dias (4 a 10 dias): un lunes feriado deja pasos de 6 y 8 dias, y un cierre de lunes a miercoles
//     (ej: huracan Sandy 2012) de 5. Velas diarias (pasos de 1 dia) siguen fallando con BTCHRE013 y una semana sin
//     velas (14 dias) sigue siendo un hueco
//   - Mensual +- 8 dias (22 a 38 dias): en EEUU los pasos van de 27 (sep 4 2018 -> oct 1) a 34 dias (dic 1 2015 ->
//     ene 4 2016); los feriados largos de otros mercados corren mas el inicio (Shanghai cierra la semana dorada de
//     octubre: sep 1 2023 -> oct 9 son 38 dias y oct 9 -> nov 1 son 23). Velas semanales (7 dias) siguen fallando con
//     BTCHRE013 y un mes sin velas (~60 dias) sigue siendo un hueco
//
// Intradia y diaria no cambian: los huecos de sesion de esas temporalidades son mas largos, nunca mas cortos
func timeframeBounds(timeframe time.Duration, allowSessionGaps bool) (time.Duration, time.Duration) {
	day := 24 * time.Hour
	if allowSessionGaps && timeframe >= 28*day {
		return timeframe - 8*day, timeframe + 8*day
	}
	if allowSessionGaps && timeframe >= 7*day {
		return timeframe - 3*day, timeframe + 3*day
	}

	tolerance := timeframeTolerance(timeframe)
	return timeframe - tolerance, timeframe + tolerance
}

// timeframeTolerance margen de la distancia entre velas sin huecos de sesion: 1 hora en temporalidades de un dia o mas
// (cambio de horario), 3 dias en la mensual (meses de 28 a 31 dias contra los 30 de ParseTimeframeTag) y 0 en intradia.
// Con allowSessionGaps la semanal y la mensual usan los limites mas amplios de timeframeBounds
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
