package backtest

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	cmm "c_trd/common"
	fv "c_trd/format_validates"
)

// Señales de un trigger a partir de su pine_code: el binario tools/pine_runner (interprete de Pine) ejecuta el codigo
// sobre las velas del dataset y entrega los mensajes de cada alert(). Cada mensaje es el mismo JSON que en vivo llega
// a POST /hook/trigger (fv.TriggerHookFormat):
//   - Con idCancel: invalida la oportunidad del trigger en curso o activa (TriggerSignal.Cancel)
//   - Sin idCancel: señal de entrada. El backtest necesita stopLoss y takeProfit: usa el primer stop loss y el ultimo
//     take profit. Si una vela tiene varias alertas de entrada cuenta la primera

// TriggerSignal alertas del trigger en una vela. StopLoss y TakeProfit solo tienen valor si Active
type TriggerSignal struct {
	// Alerta de entrada
	Active     bool
	StopLoss   float64
	TakeProfit float64
	// Alerta con idCancel
	Cancel bool
}

// PineAlert mensaje de un alert() en la vela Bar (indice desde 0)
type PineAlert struct {
	Bar     int    `json:"bar"`
	Message string `json:"message"`
}

// pineRunnerOutput salida del binario pine_runner
type pineRunnerOutput struct {
	Bars   int         `json:"bars"`
	Alerts []PineAlert `json:"alerts"`
}

// PineRunnerBin ruta del binario pine_runner: la variable de entorno o, si no existe, el nombre para buscarlo en el PATH
func PineRunnerBin() string {
	bin := strings.TrimSpace(os.Getenv(cmm.BacktestPineRunnerBinEnv))
	if bin == "" {
		return cmm.BacktestPineRunnerDefaultBin
	}
	return bin
}

// PineTimeframe periodo de Pine de la temporalidad: minutos ("60", "240") hasta un dia, "<n>D", "<n>W" y "1M" desde 28
// dias (un mes no tiene duracion fija)
func PineTimeframe(timeframe time.Duration) string {
	day := 24 * time.Hour
	week := 7 * day
	switch {
	case timeframe >= 28*day:
		return "1M"
	case timeframe%week == 0:
		return fmt.Sprintf("%dW", timeframe/week)
	case timeframe%day == 0:
		return fmt.Sprintf("%dD", timeframe/day)
	}
	return strconv.FormatInt(int64(timeframe/time.Minute), 10)
}

// RunPineScript ejecuta el codigo Pine sobre las velas con el binario bin y retorna sus alertas en orden. El CSV y el
// script se escriben en una carpeta temporal que se borra al terminar
func RunPineScript(bin string, code string, bars []Bar, timeframe time.Duration) ([]PineAlert, *cmm.ErrorHandler) {
	dir, err := os.MkdirTemp("", "ctrd-pine-*")
	if err != nil {
		return nil, cmm.NewErrorHandler(err, "No se pudo crear la carpeta temporal para ejecutar el pine_code", cmm.LevelFatal, "BTPINE001")
	}
	defer os.RemoveAll(dir)

	scriptPath := filepath.Join(dir, "trigger.pine")
	if errWrite := os.WriteFile(scriptPath, []byte(code), 0o600); errWrite != nil {
		return nil, cmm.NewErrorHandler(errWrite, "No se pudo escribir el pine_code en la carpeta temporal", cmm.LevelFatal, "BTPINE002")
	}

	barsPath := filepath.Join(dir, "bars.csv")
	if errWrite := os.WriteFile(barsPath, pineBarsCSV(bars), 0o600); errWrite != nil {
		return nil, cmm.NewErrorHandler(errWrite, "No se pudieron escribir las velas en la carpeta temporal", cmm.LevelFatal, "BTPINE003")
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.BacktestPineRunnerTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	command := exec.CommandContext(ctx, bin, PineTimeframe(timeframe), scriptPath, barsPath)
	command.Stdout = &stdout
	command.Stderr = &stderr
	errRun := command.Run()
	if ctx.Err() != nil {
		return nil, cmm.NewErrorHandler(ctx.Err(), fmt.Sprintf("El pine_code tardo mas de %s en ejecutarse", cmm.BacktestPineRunnerTimeout), cmm.LevelError, "BTPINE004")
	}

	var exitErr *exec.ExitError
	if errors.As(errRun, &exitErr) {
		detail := strings.TrimSpace(stderr.String())
		return nil, cmm.NewErrorHandler(errRun, "El pine_code no se pudo ejecutar: "+detail, cmm.LevelError, "BTPINE005")
	}
	if errRun != nil {
		return nil, cmm.NewErrorHandler(errRun, fmt.Sprintf("No se pudo ejecutar %s (revisa %s): %v", bin, cmm.BacktestPineRunnerBinEnv, errRun), cmm.LevelFatal, "BTPINE006")
	}

	output := pineRunnerOutput{}
	if errJSON := json.Unmarshal(stdout.Bytes(), &output); errJSON != nil {
		return nil, cmm.NewErrorHandler(errJSON, "La salida de pine_runner no es el JSON esperado", cmm.LevelFatal, "BTPINE007")
	}
	if output.Bars != len(bars) {
		return nil, cmm.NewErrorHandler(fmt.Errorf("bars %d output %d", len(bars), output.Bars), "pine_runner no recorrio todas las velas", cmm.LevelFatal, "BTPINE008")
	}
	if output.Alerts == nil {
		output.Alerts = []PineAlert{}
	}

	return output.Alerts, cmm.NewEmptyErrorHandler()
}

// PineCodeFailed true si el error de RunPineScript es del interprete con el codigo (pine_runner termino con error), no
// de la carpeta temporal, el binario o su salida
func PineCodeFailed(err *cmm.ErrorHandler) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr)
}

// CleanPineForBacktest copia del codigo Pine sin las llamadas request.*(...): cada una pasa a na, o a [na, ...] si es
// el lado derecho de una asignacion de tupla. El backtester solo tiene las velas del dataset (otros simbolos ya dan na)
// y el interprete no soporta todas las formas de request.security. No cambia el pine_code guardado del trigger
func CleanPineForBacktest(code string) string {
	var out strings.Builder
	i := 0
	for i < len(code) {
		switch {
		case strings.HasPrefix(code[i:], "//"):
			end := strings.IndexByte(code[i:], '\n')
			if end < 0 {
				end = len(code) - i
			}
			out.WriteString(code[i : i+end])
			i += end
		case code[i] == '"' || code[i] == '\'':
			end := pineStringEnd(code, i)
			out.WriteString(code[i:end])
			i = end
		case strings.HasPrefix(code[i:], pineRequestPrefix) && (i == 0 || !isPineIdentChar(code[i-1])):
			end := pineCallEnd(code, i+len(pineRequestPrefix))
			if end < 0 {
				out.WriteByte(code[i])
				i++
				continue
			}
			out.WriteString(pineNaFor(out.String()))
			i = end
		default:
			out.WriteByte(code[i])
			i++
		}
	}
	return out.String()
}

// Prefijo de las funciones request.* de Pine que limpia CleanPineForBacktest
const pineRequestPrefix = "request."

func isPineIdentChar(c byte) bool {
	return c == '_' || c == '.' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

// pineStringEnd indice despues de la comilla que cierra el texto que empieza en start (o el final del codigo)
func pineStringEnd(code string, start int) int {
	quote := code[start]
	for i := start + 1; i < len(code); i++ {
		if code[i] == '\\' {
			i++
			continue
		}
		if code[i] == quote || code[i] == '\n' {
			return i + 1
		}
	}
	return len(code)
}

// pineCallEnd indice despues del parentesis que cierra la llamada cuyo nombre empieza en start, o -1 si no es una
// llamada (ej: request.security sin parentesis) o los parentesis no cierran
func pineCallEnd(code string, start int) int {
	i := start
	for i < len(code) && isPineIdentChar(code[i]) {
		i++
	}
	for i < len(code) && (code[i] == ' ' || code[i] == '\t') {
		i++
	}
	if i == start || i >= len(code) || code[i] != '(' {
		return -1
	}

	depth := 0
	for i < len(code) {
		switch code[i] {
		case '"', '\'':
			i = pineStringEnd(code, i)
			continue
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return -1
}

// pineNaFor reemplazo de una llamada request.* segun lo escrito antes: [na, na] si es el lado derecho de "[a, b] =",
// si no na
func pineNaFor(before string) string {
	trimmed := strings.TrimRight(before, " \t")
	if !strings.HasSuffix(trimmed, "=") || strings.HasSuffix(trimmed, "==") {
		return "na"
	}
	trimmed = strings.TrimRight(strings.TrimSuffix(trimmed, "="), " \t")
	if strings.HasSuffix(trimmed, ":") || strings.HasSuffix(trimmed, "!") || strings.HasSuffix(trimmed, "<") || strings.HasSuffix(trimmed, ">") {
		return "na"
	}
	if !strings.HasSuffix(trimmed, "]") {
		return "na"
	}

	open := strings.LastIndexByte(trimmed, '[')
	if open < 0 {
		return "na"
	}
	names := trimmed[open+1 : len(trimmed)-1]
	if strings.ContainsAny(names, "\n()") {
		return "na"
	}

	values := make([]string, strings.Count(names, ",")+1)
	for i := range values {
		values[i] = "na"
	}
	return "[" + strings.Join(values, ", ") + "]"
}

// pineBarsCSV velas en el formato de pine_runner: time en milisegundos UNIX y volume siempre presente
func pineBarsCSV(bars []Bar) []byte {
	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	_ = writer.Write([]string{"time", "open", "high", "low", "close", "volume"})
	for _, bar := range bars {
		_ = writer.Write([]string{
			strconv.FormatInt(bar.Time.UnixMilli(), 10),
			strconv.FormatFloat(bar.Open, 'f', -1, 64),
			strconv.FormatFloat(bar.High, 'f', -1, 64),
			strconv.FormatFloat(bar.Low, 'f', -1, 64),
			strconv.FormatFloat(bar.Close, 'f', -1, 64),
			strconv.FormatFloat(bar.Volume, 'f', -1, 64),
		})
	}
	writer.Flush()
	return buffer.Bytes()
}

// SignalsFromAlerts convierte las alertas en una señal por vela (mismo indice que las velas). Una alerta que en vivo el
// hook rechazaria (no es JSON, precio o niveles no positivos) o una entrada sin stopLoss o takeProfit es un error con
// las primeras velas que fallan
func SignalsFromAlerts(bars []Bar, alerts []PineAlert) ([]TriggerSignal, *cmm.ErrorHandler) {
	signals := make([]TriggerSignal, len(bars))
	problems := []string{}
	count := 0

	for _, alert := range alerts {
		if alert.Bar < 0 || alert.Bar >= len(bars) {
			return nil, cmm.NewErrorHandler(fmt.Errorf("bar %d of %d", alert.Bar, len(bars)), "pine_runner devolvio una alerta fuera de las velas", cmm.LevelFatal, "BTPINE009")
		}

		problem := applyAlert(&signals[alert.Bar], alert.Message)
		if problem == "" {
			continue
		}

		count++
		if len(problems) < chartMaxListedProblems {
			problems = append(problems, fmt.Sprintf("%s: %s", bars[alert.Bar].Time.Format(time.RFC3339), problem))
		}
	}

	if count > 0 {
		return nil, cmm.NewErrorHandler(fmt.Errorf("%d invalid alerts", count), fmt.Sprintf("%d alertas del pine_code no sirven para el backtest: %s", count, strings.Join(problems, "; ")), cmm.LevelError, "BTPINE010")
	}

	return signals, cmm.NewEmptyErrorHandler()
}

// applyAlert suma el mensaje de una alerta a la señal de su vela. Retorna el problema o "" si es valida
func applyAlert(signal *TriggerSignal, message string) string {
	hook := fv.TriggerHookFormat{}
	if err := json.Unmarshal([]byte(message), &hook); err != nil {
		return fmt.Sprintf("el mensaje no es el JSON del hook (%v)", err)
	}

	if strings.TrimSpace(hook.IdCancel) != "" {
		signal.Cancel = true
		return ""
	}

	if hook.Price <= 0 {
		return "price debe ser mayor a 0"
	}
	if len(hook.StopLoss) == 0 || len(hook.TakeProfit) == 0 {
		return "la alerta de entrada no trae stopLoss y takeProfit"
	}
	for _, level := range append(hook.StopLoss, hook.TakeProfit...) {
		if level.Price <= 0 {
			return "los precios de stopLoss y takeProfit deben ser mayores a 0"
		}
	}

	if signal.Active {
		return ""
	}
	signal.Active = true
	signal.StopLoss = hook.StopLoss[0].Price
	signal.TakeProfit = hook.TakeProfit[len(hook.TakeProfit)-1].Price
	return ""
}
