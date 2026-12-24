package backtest_test

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"c_trd/backtest"
	cmm "c_trd/common"
	"c_trd/tests/testutil"
)

// Variable de entorno con la que el binario de las pruebas se comporta como un pine_runner falso (ver TestMain)
const fakePineRunnerEnv = "CTRD_TEST_FAKE_PINE_RUNNER"

// TestMain: con fakePineRunnerEnv el binario de las pruebas no corre las pruebas, imita una salida de pine_runner.
// Asi se prueban las respuestas que el binario real no da (salida rota, velas que no cuadran)
func TestMain(m *testing.M) {
	switch os.Getenv(fakePineRunnerEnv) {
	case "":
		os.Exit(m.Run())
	case "invalid-json":
		fmt.Println("no es json")
		os.Exit(0)
	case "missing-bars":
		fmt.Println(`{"bars":1,"alerts":[]}`)
		os.Exit(0)
	case "compile-error":
		fmt.Fprintln(os.Stderr, "el codigo Pine no compila")
		os.Exit(4)
	}
	os.Exit(1)
}

// pineBars velas diarias con close 100 + i, high close + 1 y low close - 1: el ATR de Pine siempre es 2
func pineBars(count int) []backtest.Bar {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	bars := make([]backtest.Bar, count)
	for i := range bars {
		price := 100 + float64(i)
		bars[i] = backtest.Bar{Time: start.Add(time.Duration(i) * 24 * time.Hour), Open: price, High: price + 1, Low: price - 1, Close: price, Volume: 10}
	}
	return bars
}

func TestPineTimeframe(t *testing.T) {
	t.Parallel()

	tests := []struct {
		tag  string
		want string
	}{
		{"1-MINUTE", "1"}, {"15-MINUTES", "15"}, {"1-HOUR", "60"}, {"4-HOURS", "240"},
		{"1-DAY", "1D"}, {"1-WEEK", "1W"}, {"1-MONTH", "1M"},
	}
	for _, tt := range tests {
		if got := backtest.PineTimeframe(cmm.ParseTimeframeTag(tt.tag)); got != tt.want {
			t.Errorf("PineTimeframe(%s) = %q, se esperaba %q", tt.tag, got, tt.want)
		}
	}
}

func TestSignalsFromAlerts(t *testing.T) {
	t.Parallel()

	bars := pineBars(5)
	entry := `{"idWebhook":"x","price":101,"stopLoss":[{"price":98},{"price":97}],"takeProfit":[{"price":103},{"price":106}],"metadatos":{"rsi":55}}`
	otherEntry := `{"idWebhook":"x","price":101,"stopLoss":[{"price":90}],"takeProfit":[{"price":120}]}`
	cancel := `{"idWebhook":"x","price":103,"idCancel":"6b0af2de0bbd50a0aea110bf"}`

	signals, err := backtest.SignalsFromAlerts(bars, []backtest.PineAlert{
		{Bar: 1, Message: entry}, {Bar: 1, Message: otherEntry}, {Bar: 3, Message: cancel},
	})
	testutil.RequireEmptyError(t, err)

	if len(signals) != len(bars) {
		t.Fatalf("señales = %d, se esperaba una por vela (%d)", len(signals), len(bars))
	}
	// Primer stop loss y ultimo take profit de la primera alerta de entrada de la vela
	if got := signals[1]; !got.Active || got.StopLoss != 98 || got.TakeProfit != 106 || got.Cancel {
		t.Errorf("vela 1 = %+v, se esperaba entrada con SL 98 y TP 106", got)
	}
	if got := signals[3]; got.Active || !got.Cancel {
		t.Errorf("vela 3 = %+v, se esperaba solo la cancelacion", got)
	}
	if signals[0] != (backtest.TriggerSignal{}) || signals[2] != (backtest.TriggerSignal{}) {
		t.Errorf("velas sin alertas = %+v y %+v", signals[0], signals[2])
	}
}

func TestSignalsFromAlertsErrors(t *testing.T) {
	t.Parallel()

	bars := pineBars(3)
	tests := []struct {
		name    string
		alerts  []backtest.PineAlert
		want    string
		message string
	}{
		{"vela fuera de rango", []backtest.PineAlert{{Bar: 3, Message: "{}"}}, "BTPINE009", ""},
		{"mensaje que no es JSON", []backtest.PineAlert{{Bar: 0, Message: "comprar"}}, "BTPINE010", "no es el JSON del hook"},
		{"entrada sin stop loss", []backtest.PineAlert{{Bar: 0, Message: `{"price":100,"takeProfit":[{"price":110}]}`}}, "BTPINE010", "stopLoss y takeProfit"},
		{"entrada sin precio", []backtest.PineAlert{{Bar: 0, Message: `{"stopLoss":[{"price":90}],"takeProfit":[{"price":110}]}`}}, "BTPINE010", "price"},
		{"nivel en cero", []backtest.PineAlert{{Bar: 0, Message: `{"price":100,"stopLoss":[{"price":0}],"takeProfit":[{"price":110}]}`}}, "BTPINE010", "mayores a 0"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := backtest.SignalsFromAlerts(bars, tt.alerts)
			testutil.RequireTrackingCode(t, err, tt.want)
			if tt.message != "" && !strings.Contains(err.Message, tt.message) {
				t.Errorf("mensaje = %q, se esperaba que contenga %q", err.Message, tt.message)
			}
		})
	}
}

func TestRunPineScriptErrors(t *testing.T) {
	bars := pineBars(3)

	_, err := backtest.RunPineScript("no-existe-pine-runner", "//@version=6", bars, 24*time.Hour)
	testutil.RequireTrackingCode(t, err, "BTPINE006")

	self, errSelf := os.Executable()
	if errSelf != nil {
		t.Fatalf("no se encontro el binario de las pruebas: %v", errSelf)
	}

	tests := []struct {
		mode string
		want string
	}{
		{"compile-error", "BTPINE005"},
		{"invalid-json", "BTPINE007"},
		{"missing-bars", "BTPINE008"},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			t.Setenv(fakePineRunnerEnv, tt.mode)
			_, err := backtest.RunPineScript(self, "//@version=6", bars, 24*time.Hour)
			testutil.RequireTrackingCode(t, err, tt.want)
		})
	}
}

// TestRunPineScript ejecuta el pine_runner real (JM_CTRD_PINE_RUNNER_BIN o pine_runner en el PATH). Se omite si no
// esta: en la imagen de Docker siempre esta
func TestRunPineScript(t *testing.T) {
	t.Parallel()

	bin := backtest.PineRunnerBin()
	if _, err := exec.LookPath(bin); err != nil {
		t.Skipf("pine_runner no disponible (%s): compila tools/pine_runner y define %s", bin, cmm.BacktestPineRunnerBinEnv)
	}

	code := `//@version=6
indicator("CTRD test", overlay = true)
atr = ta.atr(3)
if barstate.isconfirmed and bar_index == 5
    msg = '{"idWebhook":"{{ID_WEBHOOK}}","price":' + str.tostring(close) + ',"stopLoss":[{"price":' + str.tostring(close - 2 * atr) + '}],"takeProfit":[{"price":' + str.tostring(close + 1) + '},{"price":' + str.tostring(close + 3 * atr) + '}]}'
    alert(msg, alert.freq_once_per_bar_close)
if bar_index == 8
    alert('{"idWebhook":"x","price":' + str.tostring(close) + ',"idCancel":"6b0af2de0bbd50a0aea110bf"}', alert.freq_once_per_bar_close)
`
	bars := pineBars(12)
	alerts, err := backtest.RunPineScript(bin, code, bars, 24*time.Hour)
	testutil.RequireEmptyError(t, err)
	if len(alerts) != 2 || alerts[0].Bar != 5 || alerts[1].Bar != 8 {
		t.Fatalf("alertas = %+v, se esperaban en las velas 5 y 8", alerts)
	}

	signals, err := backtest.SignalsFromAlerts(bars, alerts)
	testutil.RequireEmptyError(t, err)
	// close 105 y ATR 2: SL 105 - 4 y ultimo TP 105 + 6
	if got := signals[5]; !got.Active || got.StopLoss != 101 || got.TakeProfit != 111 {
		t.Errorf("vela 5 = %+v, se esperaba entrada con SL 101 y TP 111", got)
	}
	if !signals[8].Cancel {
		t.Errorf("vela 8 = %+v, se esperaba la cancelacion", signals[8])
	}

	_, err = backtest.RunPineScript(bin, "//@version=6\nindicator(\"x\")\nplot(", bars, 24*time.Hour)
	testutil.RequireTrackingCode(t, err, "BTPINE005")
}

func TestCleanPineForBacktest(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		code string
		want string
	}{
		{"una llamada", `x = request.security(syminfo.tickerid, "1W", close)`, `x = na`},
		{"tupla", `[a, b, c] = request.security("FRED:M2SL", "1M", f())`, `[a, b, c] = [na, na, na]`},
		{"tipada", `float cpi = request.economic("US", "CPI")`, `float cpi = na`},
		{"dentro de una expresion", `up = request.security(s, "1W", close)[1] > nz(x)`, `up = na[1] > nz(x)`},
		{"parentesis anidados y texto", `x = request.security(s, "1W", ta.sma(close, 5) + (open))`, `x = na`},
		{"varias lineas", "x = request.security(s,\n     \"1W\", close)\ny = 1", "x = na\ny = 1"},
		{"reasignacion", `x := request.security(s, "1W", close)`, `x := na`},
		{"comparacion", `ok = 1 == request.security(s, "1W", close)`, `ok = 1 == na`},
		{"en un comentario no cambia", `x = close // request.security(s, "1W", close)`, `x = close // request.security(s, "1W", close)`},
		{"en un texto no cambia", `msg = "request.security(x)"`, `msg = "request.security(x)"`},
		{"sin llamada no cambia", `x = myrequest.security(close)`, `x = myrequest.security(close)`},
		{"parentesis sin cerrar no cambia", `x = request.security(s, "1W"`, `x = request.security(s, "1W"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := backtest.CleanPineForBacktest(tt.code); got != tt.want {
				t.Errorf("CleanPineForBacktest(%q) = %q, se esperaba %q", tt.code, got, tt.want)
			}
		})
	}
}

// TestCleanPineForBacktestRunner el pine_runner real falla con request.security de una funcion que retorna tupla y
// corre la copia limpia. Se omite sin pine_runner
func TestCleanPineForBacktestRunner(t *testing.T) {
	t.Parallel()

	bin := backtest.PineRunnerBin()
	if _, err := exec.LookPath(bin); err != nil {
		t.Skipf("pine_runner no disponible (%s): compila tools/pine_runner y define %s", bin, cmm.BacktestPineRunnerBinEnv)
	}

	code := `//@version=6
indicator("CTRD test")
f() =>
    [close, ta.sma(close, 2)]
[weekly, weeklySma] = request.security(syminfo.tickerid, "1W", f())
if bar_index == 5 and na(weekly)
    alert('{"idWebhook":"x","price":' + str.tostring(close) + ',"stopLoss":[{"price":1}],"takeProfit":[{"price":200}]}', alert.freq_once_per_bar_close)
`
	bars := pineBars(12)
	_, err := backtest.RunPineScript(bin, code, bars, 24*time.Hour)
	testutil.RequireTrackingCode(t, err, "BTPINE005")
	if !backtest.PineCodeFailed(err) {
		t.Errorf("PineCodeFailed(%v) = false, se esperaba true", err)
	}

	alerts, err := backtest.RunPineScript(bin, backtest.CleanPineForBacktest(code), bars, 24*time.Hour)
	testutil.RequireEmptyError(t, err)
	if len(alerts) != 1 || alerts[0].Bar != 5 {
		t.Fatalf("alertas = %+v, se esperaba una en la vela 5", alerts)
	}
}

// TestPineCodeFailedInfrastructure sin binario o sin error no es un fallo del codigo Pine: no se reintenta limpio
func TestPineCodeFailedInfrastructure(t *testing.T) {
	t.Parallel()

	_, err := backtest.RunPineScript("no-existe-pine-runner", "//@version=6", pineBars(3), 24*time.Hour)
	testutil.RequireTrackingCode(t, err, "BTPINE006")
	if backtest.PineCodeFailed(err) {
		t.Errorf("PineCodeFailed(BTPINE006) = true, se esperaba false")
	}
	if backtest.PineCodeFailed(cmm.NewEmptyErrorHandler()) {
		t.Errorf("PineCodeFailed(vacio) = true, se esperaba false")
	}
}
