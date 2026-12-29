package services_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/providers"
	"c_trd/services"
	"c_trd/tests/testutil"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func pointValues(points []providers.GoogleTrendsFilePoint) []float64 {
	values := make([]float64, len(points))
	for i, point := range points {
		values[i] = point.Value
	}
	return values
}

func TestParseGoogleTrendsCSVService_WeeklyExport(t *testing.T) {
	t.Parallel()

	content := testutil.ReadFixture(t, "google_trends_weekly.csv")
	// La ultima semana (27 sep) termina el 4 de octubre, antes de la subida
	uploadedAt := time.Date(2026, 10, 5, 12, 0, 0, 0, time.UTC)

	series, err := services.ParseGoogleTrendsCSVService(content, uploadedAt)

	testutil.RequireEmptyError(t, err)
	if series.Keyword != "bitcoin" {
		t.Errorf("keyword = %q, se esperaba bitcoin", series.Keyword)
	}
	if series.PeriodSeconds != int64(7*24*time.Hour/time.Second) {
		t.Errorf("periodSeconds = %d, se esperaba una semana", series.PeriodSeconds)
	}
	// "<1" se interpreta como 0
	if want := []float64{40, 0, 75, 100}; !slices.Equal(pointValues(series.Points), want) {
		t.Errorf("valores = %v, se esperaba %v", pointValues(series.Points), want)
	}
}

func TestParseGoogleTrendsCSVService_DropsIncompleteLastPeriod(t *testing.T) {
	t.Parallel()

	content := testutil.ReadFixture(t, "google_trends_weekly.csv")
	// El 1 de octubre la semana del 27 de septiembre aun no termina
	uploadedAt := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)

	series, err := services.ParseGoogleTrendsCSVService(content, uploadedAt)

	testutil.RequireEmptyError(t, err)
	if want := []float64{40, 0, 75}; !slices.Equal(pointValues(series.Points), want) {
		t.Errorf("valores = %v, se esperaba %v", pointValues(series.Points), want)
	}
}

func TestParseGoogleTrendsCSVService_Formats(t *testing.T) {
	t.Parallel()

	uploadedAt := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		content    string
		wantPeriod time.Duration
		wantPoints int
	}{
		{"exportacion con BOM", "\xef\xbb\xbfDay,eth: (Worldwide)\n2026-09-01,1\n2026-09-02,2\n2026-09-03,3\n", 24 * time.Hour, 3},
		{"exportacion por hora", "Time,eth: (Worldwide)\n2026-09-01T10,1\n2026-09-01T11,2\n", time.Hour, 2},
		{"exportacion mensual", "Month,eth: (Worldwide)\n2026-07,1\n2026-08,2\n2026-09,3\n", 31 * 24 * time.Hour, 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			series, err := services.ParseGoogleTrendsCSVService([]byte(tt.content), uploadedAt)

			testutil.RequireEmptyError(t, err)
			if series.Keyword != "eth" {
				t.Errorf("keyword = %q, se esperaba eth", series.Keyword)
			}
			if got := time.Duration(series.PeriodSeconds) * time.Second; got != tt.wantPeriod {
				t.Errorf("periodo = %v, se esperaba %v", got, tt.wantPeriod)
			}
			if len(series.Points) != tt.wantPoints {
				t.Errorf("puntos = %d, se esperaban %d", len(series.Points), tt.wantPoints)
			}
		})
	}
}

func TestParseGoogleTrendsCSVService_Errors(t *testing.T) {
	t.Parallel()

	uploadedAt := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name         string
		content      string
		wantTracking string
	}{
		{"filas despues de los datos", "Week,a: (W)\n2026-09-06,1\n2026-09-13,2\ntotal,3\n", "SOPRE007"},
		{"comparacion de varias busquedas", "Week,a: (W),b: (W)\n2026-09-06,1,2\n", "SOPRE008"},
		{"fechas desordenadas", "Week,a: (W)\n2026-09-13,1\n2026-09-06,2\n", "SOPRE009"},
		{"fechas repetidas", "Week,a: (W)\n2026-09-06,1\n2026-09-06,2\n", "SOPRE009"},
		{"una sola fecha", "Week,a: (W)\n2026-09-06,1\n", "SOPRE010"},
		{"sin datos", "Category: All categories\n", "SOPRE010"},
		{"valor no numerico", "Week,a: (W)\n2026-09-06,abc\n", "SOPRE019"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := services.ParseGoogleTrendsCSVService([]byte(tt.content), uploadedAt)
			testutil.RequireTrackingCode(t, err, tt.wantTracking)
		})
	}

	t.Run("menos de 2 periodos completos", func(t *testing.T) {
		t.Parallel()

		// La segunda semana aun no termina, queda un solo periodo completo
		content := "Week,a: (W)\n2026-09-06,1\n2026-09-13,2\n"
		_, err := services.ParseGoogleTrendsCSVService([]byte(content), time.Date(2026, 9, 15, 0, 0, 0, 0, time.UTC))
		testutil.RequireTrackingCode(t, err, "SOPRE011")
	})
}

// TestGoogleTrendsFileService no es paralela porque t.Setenv cambia la carpeta de los CSV
func TestGoogleTrendsFileService(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(cmm.GoogleTrendsDirEnv, dir)

	t.Run("guarda y lee el CSV del asset", func(t *testing.T) {
		idAsset := primitive.NewObjectID()

		testutil.RequireEmptyError(t, services.SaveGoogleTrendsFileService(idAsset, testutil.ReadFixture(t, "google_trends_weekly.csv")))

		series, err := services.GetGoogleTrendsFileService(idAsset)
		testutil.RequireEmptyError(t, err)
		if series.IDAsset != idAsset.Hex() {
			t.Errorf("idAsset = %s, se esperaba %s", series.IDAsset, idAsset.Hex())
		}
		if len(series.Points) != 4 {
			t.Errorf("puntos = %d, se esperaban 4", len(series.Points))
		}
	})

	t.Run("reemplaza el CSV anterior sin dejar temporales", func(t *testing.T) {
		idAsset := primitive.NewObjectID()
		newContent := []byte("Day,eth: (Worldwide)\n2026-09-01,1\n2026-09-02,2\n2026-09-03,3\n")

		testutil.RequireEmptyError(t, services.SaveGoogleTrendsFileService(idAsset, testutil.ReadFixture(t, "google_trends_weekly.csv")))
		testutil.RequireEmptyError(t, services.SaveGoogleTrendsFileService(idAsset, newContent))

		series, err := services.GetGoogleTrendsFileService(idAsset)
		testutil.RequireEmptyError(t, err)
		if series.Keyword != "eth" {
			t.Errorf("keyword = %q, se esperaba el CSV nuevo (eth)", series.Keyword)
		}

		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			t.Fatalf("ReadDir: %v", readErr)
		}
		for _, entry := range entries {
			if filepath.Ext(entry.Name()) != ".csv" {
				t.Errorf("archivo inesperado en la carpeta: %s", entry.Name())
			}
		}
	})

	t.Run("asset sin CSV", func(t *testing.T) {
		_, err := services.GetGoogleTrendsFileService(primitive.NewObjectID())
		testutil.RequireTrackingCode(t, err, "SOPRE016")
	})
}

func ptr[T any](v T) *T { return &v }

// newTestApi API de query con data fija y un parametro de cada tipo
func newTestApi() models.ApisModelType {
	return models.ApisModelType{
		Method:         "get",
		URL:            "https://www.alphavantage.co/query",
		DataLocation:   cmm.ApiDataLocationQuery,
		Headers:        map[string]string{"Accept": "application/json"},
		Data:           primitive.D{{Key: "function", Value: "REALTIME_PUT_CALL_RATIO"}, {Key: "version", Value: int32(2)}},
		Auth:           &providers.HTTPAuth{Type: "API_KEY", Key: "apikey", In: "QUERY", Value: "viejo-secreto"},
		RetryPolicy:    &providers.RetryPolicy{MaxRetries: 2, DelayMs: 500},
		TimeoutSeconds: 15,
		Parameters: []models.ApiParameter{
			{Name: "symbol", DataType: cmm.ApiParameterTypeString, IsRequired: true},
			{Name: "limit", DataType: cmm.ApiParameterTypeInteger, DefaultValue: ptr("10")},
			{Name: "ratio", DataType: cmm.ApiParameterTypeFloat},
			{Name: "adjusted", DataType: cmm.ApiParameterTypeBoolean},
			{Name: "from", DataType: cmm.ApiParameterTypeDate},
			{Name: "interval", DataType: cmm.ApiParameterTypeString, Options: &models.ApiParameterOptions{
				Source: cmm.ApiParameterOptionsStatic,
				Values: []models.ApiParameterOption{{Value: "daily", Label: "Diario"}, {Value: "weekly", Label: "Semanal"}},
			}},
			{Name: "exchange", DataType: cmm.ApiParameterTypeString, Options: &models.ApiParameterOptions{Source: cmm.ApiParameterOptionsApi}},
		},
	}
}

func TestBuildConditionHTTPRequestService_Query(t *testing.T) {
	t.Parallel()

	api := newTestApi()
	config, err := services.BuildConditionHTTPRequestService(api, map[string]string{
		"symbol": "AAPL", "ratio": "1.5", "adjusted": "true", "from": "2026-01-31", "interval": "weekly", "exchange": "NYSE",
	})
	testutil.RequireEmptyError(t, err)

	// La data fija, los parametros enviados y los valores por defecto van por query
	want := map[string]string{
		"function": "REALTIME_PUT_CALL_RATIO", "version": "2",
		"symbol": "AAPL", "limit": "10", "ratio": "1.5", "adjusted": "true", "from": "2026-01-31", "interval": "weekly", "exchange": "NYSE",
	}
	if !reflect.DeepEqual(config.QueryData, want) {
		t.Errorf("query_data = %v, want %v", config.QueryData, want)
	}
	if config.BodyData != nil {
		t.Errorf("body_data = %v, una API QUERY no envia body", config.BodyData)
	}
	if config.Method != "GET" || config.URL != api.URL || config.DataLocation != cmm.ApiDataLocationQuery || config.TimeoutSeconds != 15 {
		t.Errorf("config = %+v, se esperaba la configuracion de la API", config)
	}

	// El auth y los reintentos se copian, nunca con el secreto y sin compartir memoria con la API
	if config.Auth == nil || config.Auth.Key != "apikey" || config.Auth.Value != "" || config.Auth == api.Auth {
		t.Errorf("auth = %+v, se esperaba una copia sin secreto", config.Auth)
	}
	if config.RetryPolicy == nil || *config.RetryPolicy != *api.RetryPolicy || config.RetryPolicy == api.RetryPolicy {
		t.Errorf("retry_policy = %+v, se esperaba una copia de %+v", config.RetryPolicy, api.RetryPolicy)
	}
	config.Headers["Accept"] = "text/plain"
	if api.Headers["Accept"] != "application/json" {
		t.Error("los headers de la condicion no pueden compartir el mapa de la API")
	}
}

func TestBuildConditionHTTPRequestService_Body(t *testing.T) {
	t.Parallel()

	api := newTestApi()
	api.Method = "POST"
	api.DataLocation = "body"
	api.Auth = nil
	api.RetryPolicy = nil

	config, err := services.BuildConditionHTTPRequestService(api, map[string]string{"symbol": "AAPL", "ratio": "0.6", "adjusted": "0"})
	testutil.RequireEmptyError(t, err)

	// El body conserva los tipos de dato para enviarse como JSON
	want := map[string]any{
		"function": "REALTIME_PUT_CALL_RATIO", "version": int32(2),
		"symbol": "AAPL", "limit": int64(10), "ratio": 0.6, "adjusted": false,
	}
	if !reflect.DeepEqual(config.BodyData, want) {
		t.Errorf("body_data = %#v, want %#v", config.BodyData, want)
	}
	if config.QueryData != nil {
		t.Errorf("query_data = %v, una API BODY no envia query", config.QueryData)
	}
	if config.DataLocation != cmm.ApiDataLocationBody || config.Auth != nil || config.RetryPolicy != nil {
		t.Errorf("config = %+v, se esperaba BODY sin auth ni reintentos", config)
	}
}

func TestBuildConditionHTTPRequestService_WithoutData(t *testing.T) {
	t.Parallel()

	// Una API sin parametros ni data fija no necesita data_location
	api := models.ApisModelType{Method: "GET", URL: "http://localhost:8080/operation/google_trends/series"}
	config, err := services.BuildConditionHTTPRequestService(api, nil)

	testutil.RequireEmptyError(t, err)
	if config.QueryData != nil || config.BodyData != nil {
		t.Errorf("config = %+v, no se esperaba data", config)
	}
}

func TestBuildConditionHTTPRequestService_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		edit         func(api *models.ApisModelType)
		parameters   map[string]string
		wantTracking string
	}{
		{name: "metodo no soportado", edit: func(a *models.ApisModelType) { a.Method = "TRACE" }, wantTracking: "SOPRE027"},
		{name: "sin metodo", edit: func(a *models.ApisModelType) { a.Method = "" }, wantTracking: "SOPRE027"},
		{name: "url sin esquema", edit: func(a *models.ApisModelType) { a.URL = "www.alphavantage.co/query" }, wantTracking: "SOPRE028"},
		{name: "url ftp", edit: func(a *models.ApisModelType) { a.URL = "ftp://alphavantage.co" }, wantTracking: "SOPRE028"},
		{name: "parametro desconocido", parameters: map[string]string{"symbol": "AAPL", "apikey": "x"}, wantTracking: "SOPRE029"},
		{name: "falta un requerido", parameters: map[string]string{"limit": "5"}, wantTracking: "SOPRE030"},
		{name: "parametro reemplaza la data fija", wantTracking: "SOPRE031", parameters: map[string]string{"symbol": "AAPL"},
			edit: func(a *models.ApisModelType) { a.Data = primitive.D{{Key: "symbol", Value: "MSFT"}} }},
		{name: "body en GET", parameters: map[string]string{"symbol": "AAPL"}, wantTracking: "SOPRE032",
			edit: func(a *models.ApisModelType) { a.DataLocation = cmm.ApiDataLocationBody }},
		{name: "data_location invalido", parameters: map[string]string{"symbol": "AAPL"}, wantTracking: "SOPRE033",
			edit: func(a *models.ApisModelType) { a.DataLocation = "PATH" }},
		{name: "opcion STATIC invalida", parameters: map[string]string{"symbol": "AAPL", "interval": "monthly"}, wantTracking: "SOPRE034"},
		{name: "origen de opciones desconocido", parameters: map[string]string{"symbol": "AAPL"}, wantTracking: "SOPRE035",
			edit: func(a *models.ApisModelType) {
				a.Parameters[0].Options = &models.ApiParameterOptions{Source: "DATABASE"}
			}},
		{name: "tipo de dato desconocido", parameters: map[string]string{"symbol": "AAPL"}, wantTracking: "SOPRE036",
			edit: func(a *models.ApisModelType) { a.Parameters[0].DataType = "ARRAY" }},
		{name: "entero invalido", parameters: map[string]string{"symbol": "AAPL", "limit": "1.5"}, wantTracking: "SOPRE037"},
		{name: "decimal invalido", parameters: map[string]string{"symbol": "AAPL", "ratio": "alto"}, wantTracking: "SOPRE037"},
		{name: "booleano invalido", parameters: map[string]string{"symbol": "AAPL", "adjusted": "si"}, wantTracking: "SOPRE037"},
		{name: "fecha invalida", parameters: map[string]string{"symbol": "AAPL", "from": "31/01/2026"}, wantTracking: "SOPRE037"},
		{name: "valor por defecto invalido", parameters: map[string]string{"symbol": "AAPL"}, wantTracking: "SOPRE037",
			edit: func(a *models.ApisModelType) { a.Parameters[1].DefaultValue = ptr("diez") }},
		{name: "data fija que no es objeto", parameters: map[string]string{"symbol": "AAPL"}, wantTracking: "SOPRE038",
			edit: func(a *models.ApisModelType) { a.Data = primitive.A{"function"} }},
		{name: "data fija anidada por query", parameters: map[string]string{"symbol": "AAPL"}, wantTracking: "SOPRE039",
			edit: func(a *models.ApisModelType) {
				a.Data = primitive.D{{Key: "filters", Value: primitive.D{{Key: "a", Value: 1}}}}
			}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			api := newTestApi()
			if tt.edit != nil {
				tt.edit(&api)
			}

			_, err := services.BuildConditionHTTPRequestService(api, tt.parameters)
			testutil.RequireTrackingCode(t, err, tt.wantTracking)
		})
	}
}

// newTestCallback callback con un umbral requerido y una ventana opcional con valor por defecto
func newTestCallback() providers.CallbackDefinition {
	window := "12"
	return providers.CallbackDefinition{
		ID: "TestCallback",
		Parameters: []providers.CallbackParameter{
			{Name: "threshold", Label: "Umbral", DataType: cmm.ApiParameterTypeFloat, IsRequired: true},
			{Name: "window", Label: "Ventana", DataType: cmm.ApiParameterTypeInteger, DefaultValue: &window},
			{Name: "inclusive", Label: "Incluye el umbral", DataType: cmm.ApiParameterTypeBoolean},
		},
	}
}

func TestBuildConditionCallbackParametersService(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		callback   providers.CallbackDefinition
		parameters map[string]string
		want       map[string]any
	}{
		{name: "valores tipados y default", callback: newTestCallback(), parameters: map[string]string{"threshold": "60.5"},
			want: map[string]any{"threshold": 60.5, "window": int64(12)}},
		{name: "reemplaza el default y agrega el opcional", callback: newTestCallback(), parameters: map[string]string{"threshold": "60", "window": "4", "inclusive": "true"},
			want: map[string]any{"threshold": 60.0, "window": int64(4), "inclusive": true}},
		{name: "callback sin parametros", callback: providers.CallbackDefinition{ID: "SinParametros"}, parameters: nil,
			want: map[string]any{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := services.BuildConditionCallbackParametersService(tt.callback, tt.parameters)
			testutil.RequireEmptyError(t, err)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parameters_callback = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestBuildConditionCallbackParametersService_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		callback     providers.CallbackDefinition
		parameters   map[string]string
		wantTracking string
	}{
		{name: "parametro que el callback no acepta", callback: newTestCallback(), parameters: map[string]string{"threshold": "60", "symbol": "AAPL"}, wantTracking: "SOPRE051"},
		{name: "callback sin parametros recibe uno", callback: providers.CallbackDefinition{ID: "SinParametros"}, parameters: map[string]string{"threshold": "60"}, wantTracking: "SOPRE051"},
		{name: "falta el requerido", callback: newTestCallback(), parameters: map[string]string{"window": "4"}, wantTracking: "SOPRE052"},
		{name: "valor que no es del tipo", callback: newTestCallback(), parameters: map[string]string{"threshold": "alto"}, wantTracking: "SOPRE037"},
		{name: "tipo de dato no soportado", callback: providers.CallbackDefinition{Parameters: []providers.CallbackParameter{{Name: "list", DataType: "ARRAY", IsRequired: true}}},
			parameters: map[string]string{"list": "a,b"}, wantTracking: "SOPRE036"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := services.BuildConditionCallbackParametersService(tt.callback, tt.parameters)
			testutil.RequireTrackingCode(t, err, tt.wantTracking)
		})
	}
}

// newRangeTestCallback callback con un umbral FLOAT en [0, 100], una ventana INTEGER mayor o igual a 1 y un texto
// con limites que se ignoran porque no es numerico
func newRangeTestCallback() providers.CallbackDefinition {
	zero, one, hundred := 0.0, 1.0, 100.0
	return providers.CallbackDefinition{
		ID: "RangeTestCallback",
		Parameters: []providers.CallbackParameter{
			{Name: "threshold", Label: "Umbral", DataType: cmm.ApiParameterTypeFloat, IsRequired: true, MinValue: &zero, MaxValue: &hundred},
			{Name: "window", Label: "Ventana", DataType: cmm.ApiParameterTypeInteger, MinValue: &one},
			{Name: "symbol", Label: "Simbolo", DataType: cmm.ApiParameterTypeString, MinValue: &one, MaxValue: &one},
		},
	}
}

func TestBuildConditionCallbackParametersService_Range(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		parameters   map[string]string
		wantTracking string
	}{
		{"limite inferior incluido", map[string]string{"threshold": "0"}, ""},
		{"limite superior incluido", map[string]string{"threshold": "100"}, ""},
		{"dentro del rango", map[string]string{"threshold": "25.5", "window": "1"}, ""},
		{"sin limite superior", map[string]string{"threshold": "50", "window": "1000"}, ""},
		{"texto ignora los limites", map[string]string{"threshold": "50", "symbol": "USDT"}, ""},
		{"negativo", map[string]string{"threshold": "-1"}, "SOPRE053"},
		{"negativo decimal", map[string]string{"threshold": "-0.01"}, "SOPRE053"},
		{"mayor al maximo", map[string]string{"threshold": "100.1"}, "SOPRE053"},
		{"entero menor al minimo", map[string]string{"threshold": "50", "window": "0"}, "SOPRE053"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := services.BuildConditionCallbackParametersService(newRangeTestCallback(), tt.parameters)

			if tt.wantTracking != "" {
				testutil.RequireTrackingCode(t, err, tt.wantTracking)
				return
			}
			testutil.RequireEmptyError(t, err)
		})
	}
}

func TestBuildConditionCallbackParametersService_RangeErrorDetail(t *testing.T) {
	t.Parallel()

	// El detalle del log debe tener los limites y no las direcciones de memoria de MinValue y MaxValue
	_, err := services.BuildConditionCallbackParametersService(newRangeTestCallback(), map[string]string{"threshold": "150"})

	testutil.RequireTrackingCode(t, err, "SOPRE053")
	want := `parameter "threshold" value 150 not entre 0 y 100`
	if err.Err == nil || err.Err.Error() != want {
		t.Errorf("detalle = %v, want %q", err.Err, want)
	}
}

func TestBuildConditionCallbackParametersService_RegisteredThreshold(t *testing.T) {
	t.Parallel()

	// Los callbacks reales de CoinMarketCap rechazan un umbral negativo al crear la condicion
	for _, name := range []string{"FearAndGreedBelow", "BtcDominanceAbove", "UsdtDominanceBelow", "Others3DominanceAbove"} {
		_, err := services.BuildConditionCallbackParametersService(providers.FunctionRegistry[name], map[string]string{"threshold": "-5"})
		testutil.RequireTrackingCode(t, err, "SOPRE053")
	}
}

// incompatibleCondition condicion guardada; todas leen la misma API y peticion salvo que se cambie
func incompatibleCondition(callback string, params map[string]any) models.ConditionsModelType {
	return models.ConditionsModelType{
		ID: primitive.NewObjectID(), Tag: callback, CallbackFunction: callback, ParametersCallback: params,
		IDApi:       incompatibleApi,
		HttpRequest: providers.HTTPRequestConfig{URL: "https://api.example.com/v1", Method: "GET"},
	}
}

var incompatibleApi = primitive.NewObjectID()

func TestFindIncompatibleConditionsService(t *testing.T) {
	t.Parallel()

	fear := incompatibleCondition("FearAndGreedFear", map[string]any{})
	fearCopy := fear
	fearCopy.ID = primitive.NewObjectID()
	fredRising := incompatibleCondition("FredSeriesRising", map[string]any{})
	fredFallingOther := incompatibleCondition("FredSeriesFalling", map[string]any{})
	fredFallingOther.HttpRequest.QueryData = map[string]string{"series_id": "DGS10"}
	fearOtherApi := incompatibleCondition("FearAndGreedGreed", map[string]any{})
	fearOtherApi.IDApi = primitive.NewObjectID()
	// Dos condiciones de webhook tienen API, request y callback vacios: no por eso son la misma condicion
	webhookA := models.ConditionsModelType{ID: primitive.NewObjectID(), Tag: "WEBHOOK-A", IsWebhookOnly: true, ParametersCallback: map[string]any{}}
	webhookB := models.ConditionsModelType{ID: primitive.NewObjectID(), Tag: "WEBHOOK-B", IsWebhookOnly: true, ParametersCallback: map[string]any{}}

	tests := []struct {
		name       string
		conditions []models.ConditionsModelType
		want       string
	}{
		{"sin condiciones", nil, ""},
		{"compatibles", []models.ConditionsModelType{fear, incompatibleCondition("BtcDominanceAbove60", map[string]any{}), fredRising}, ""},
		{"zonas excluyentes", []models.ConditionsModelType{fear, incompatibleCondition("FearAndGreedGreed", map[string]any{})}, "excluyentes"},
		{"zonas de otra API", []models.ConditionsModelType{fear, fearOtherApi}, ""},
		{"misma condicion", []models.ConditionsModelType{fear, fearCopy}, "misma condicion"},
		{"dos condiciones de webhook", []models.ConditionsModelType{webhookA, webhookB, fear}, ""},
		{"FED excluyentes", []models.ConditionsModelType{incompatibleCondition("FedNextMeetingCutLikely", map[string]any{}), incompatibleCondition("FedNextMeetingHikeLikely", map[string]any{})}, "excluyentes"},
		{"FRED misma serie", []models.ConditionsModelType{fredRising, incompatibleCondition("FredSeriesFalling", map[string]any{})}, "excluyentes"},
		{"FRED otra serie", []models.ConditionsModelType{fredRising, fredFallingOther}, ""},
		{"umbrales sin rango", []models.ConditionsModelType{
			incompatibleCondition("FearAndGreedBelow", map[string]any{"threshold": int64(25)}),
			incompatibleCondition("FearAndGreedAbove", map[string]any{"threshold": 30.0}),
		}, "> 30 y < 25"},
		{"umbrales con rango (int32 de Mongo)", []models.ConditionsModelType{
			incompatibleCondition("FearAndGreedBelow", map[string]any{"threshold": int64(25)}),
			incompatibleCondition("FearAndGreedAbove", map[string]any{"threshold": int32(20)}),
		}, ""},
		{"espejo OTHERS2 sin rango", []models.ConditionsModelType{
			incompatibleCondition("BtcDominanceAbove60", map[string]any{}),
			incompatibleCondition("Others2DominanceAbove", map[string]any{"threshold": 45.0}),
		}, "> 60 y < 55"},
		{"espejo OTHERS2 con rango", []models.ConditionsModelType{
			incompatibleCondition("BtcDominanceAbove60", map[string]any{}),
			incompatibleCondition("Others2DominanceAbove", map[string]any{"threshold": 35.0}),
		}, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			problems := services.FindIncompatibleConditionsService(tt.conditions)
			if tt.want == "" {
				if len(problems) != 0 {
					t.Fatalf("problemas = %v, se esperaba ninguno", problems)
				}
				return
			}
			if len(problems) != 1 || !strings.Contains(problems[0], tt.want) {
				t.Fatalf("problemas = %v, se esperaba uno con %q", problems, tt.want)
			}
		})
	}
}

// ---------- Portfolio ----------

// portfolioTx transaccion de un asset para reconstruir posiciones, el dia es el orden de ejecucion
func portfolioTx(idAsset primitive.ObjectID, status cmm.CatalogStatus, day int, quantity, value, fee float64) models.PortfolioTransactionsModelType {
	executedAt := time.Date(2026, 10, day, 12, 0, 0, 0, time.UTC)
	return models.PortfolioTransactionsModelType{
		ID:                 primitive.NewObjectID(),
		TagTypeTransaction: status.Tag,
		IDAsset:            &idAsset,
		TagAsset:           "ASSET-BTC",
		NameAsset:          "Bitcoin",
		Quantity:           quantity,
		Value:              value,
		Fee:                fee,
		ExecutedAt:         executedAt,
		CreatedDate:        executedAt,
	}
}

// requireAmount compara montos en float64 con margen de redondeo
func requireAmount(t *testing.T, field string, got, want float64) {
	t.Helper()
	if diff := got - want; diff > 1e-6 || diff < -1e-6 {
		t.Errorf("%s = %v, se esperaba %v", field, got, want)
	}
}

func TestBuildPortfolioAssetPositionService(t *testing.T) {
	t.Parallel()

	idAsset := primitive.NewObjectID()
	buy, sell, dividend := cmm.TransactionTypeBuy, cmm.TransactionTypeSell, cmm.TransactionTypeDividend

	tests := []struct {
		name         string
		transactions []models.PortfolioTransactionsModelType
		quantity     float64
		averageCost  float64
		costBasis    float64
		realizedPnL  float64
	}{
		{
			name:         "una compra con comision",
			transactions: []models.PortfolioTransactionsModelType{portfolioTx(idAsset, buy, 1, 2, 200, 2)},
			quantity:     2, averageCost: 101, costBasis: 202,
		},
		{
			name: "dos compras promedian el costo",
			transactions: []models.PortfolioTransactionsModelType{
				portfolioTx(idAsset, buy, 1, 1, 100, 0),
				portfolioTx(idAsset, buy, 2, 1, 200, 0),
			},
			quantity: 2, averageCost: 150, costBasis: 300,
		},
		{
			name: "venta parcial realiza ganancia y no cambia el costo promedio",
			transactions: []models.PortfolioTransactionsModelType{
				portfolioTx(idAsset, buy, 1, 2, 200, 0),
				portfolioTx(idAsset, sell, 2, 1, 150, 1),
			},
			quantity: 1, averageCost: 100, costBasis: 100, realizedPnL: 49,
		},
		{
			name: "venta total deja la posicion en cero con la ganancia realizada",
			transactions: []models.PortfolioTransactionsModelType{
				portfolioTx(idAsset, buy, 1, 0.3, 30, 0),
				portfolioTx(idAsset, sell, 2, 0.1, 5, 0),
				portfolioTx(idAsset, sell, 3, 0.2, 10, 0),
			},
			quantity: 0, averageCost: 0, costBasis: 0, realizedPnL: -15,
		},
		{
			name: "dividendo suma a la ganancia realizada sin mover la cantidad",
			transactions: []models.PortfolioTransactionsModelType{
				portfolioTx(idAsset, buy, 1, 10, 1000, 0),
				portfolioTx(idAsset, dividend, 2, 0, 25, 0.5),
			},
			quantity: 10, averageCost: 100, costBasis: 1000, realizedPnL: 24.5,
		},
		{
			name: "se ordenan por fecha de ejecucion y no por el orden recibido",
			transactions: []models.PortfolioTransactionsModelType{
				portfolioTx(idAsset, sell, 5, 1, 300, 0),
				portfolioTx(idAsset, buy, 1, 1, 100, 0),
			},
			quantity: 0, realizedPnL: 200,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			position, exists, err := services.BuildPortfolioAssetPositionService(tt.transactions)

			testutil.RequireEmptyError(t, err)
			if !exists {
				t.Fatal("con transacciones el asset debe seguir en el portfolio")
			}
			requireAmount(t, "quantity", position.Quantity, tt.quantity)
			requireAmount(t, "averageCost", position.AverageCost, tt.averageCost)
			requireAmount(t, "costBasis", position.CostBasis, tt.costBasis)
			requireAmount(t, "realizedPnl", position.RealizedPnL, tt.realizedPnL)
			if position.IDAsset != idAsset || position.TagAsset != "ASSET-BTC" {
				t.Errorf("asset = %s %q, se esperaba el de las transacciones", position.IDAsset.Hex(), position.TagAsset)
			}
		})
	}
}

func TestBuildPortfolioAssetPositionService_Errors(t *testing.T) {
	t.Parallel()

	idAsset := primitive.NewObjectID()

	tests := []struct {
		name         string
		transactions []models.PortfolioTransactionsModelType
		wantTracking string
	}{
		{"venta sin compras", []models.PortfolioTransactionsModelType{
			portfolioTx(idAsset, cmm.TransactionTypeSell, 1, 1, 100, 0),
		}, "SOPRE073"},
		{"venta mayor a lo disponible en ese momento", []models.PortfolioTransactionsModelType{
			portfolioTx(idAsset, cmm.TransactionTypeBuy, 1, 1, 100, 0),
			portfolioTx(idAsset, cmm.TransactionTypeSell, 2, 2, 300, 0),
			portfolioTx(idAsset, cmm.TransactionTypeBuy, 3, 5, 500, 0),
		}, "SOPRE073"},
		{"deposito entre las transacciones del asset", []models.PortfolioTransactionsModelType{
			portfolioTx(idAsset, cmm.TransactionTypeDeposit, 1, 0, 100, 0),
		}, "SOPRE074"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, _, err := services.BuildPortfolioAssetPositionService(tt.transactions)
			testutil.RequireTrackingCode(t, err, tt.wantTracking)
		})
	}
}

func TestBuildPortfolioAssetPositionService_NoTransactions(t *testing.T) {
	t.Parallel()

	_, exists, err := services.BuildPortfolioAssetPositionService(nil)

	testutil.RequireEmptyError(t, err)
	if exists {
		t.Error("sin transacciones el asset sale del portfolio")
	}
}

func TestSetPortfolioAssetPositionService(t *testing.T) {
	t.Parallel()

	btc, eth, sol := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	assets := []models.PortfolioAsset{{IDAsset: btc, Quantity: 1}, {IDAsset: eth, Quantity: 2}}

	tests := []struct {
		name         string
		idAsset      primitive.ObjectID
		position     *models.PortfolioAsset
		wantAssets   []primitive.ObjectID
		wantQuantity map[primitive.ObjectID]float64
	}{
		{"reemplaza en su lugar", btc, &models.PortfolioAsset{IDAsset: btc, Quantity: 5}, []primitive.ObjectID{btc, eth}, map[primitive.ObjectID]float64{btc: 5, eth: 2}},
		{"agrega al final", sol, &models.PortfolioAsset{IDAsset: sol, Quantity: 3}, []primitive.ObjectID{btc, eth, sol}, map[primitive.ObjectID]float64{btc: 1, eth: 2, sol: 3}},
		{"quita el asset", btc, nil, []primitive.ObjectID{eth}, map[primitive.ObjectID]float64{eth: 2}},
		{"quitar uno que no esta no cambia nada", sol, nil, []primitive.ObjectID{btc, eth}, map[primitive.ObjectID]float64{btc: 1, eth: 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := services.SetPortfolioAssetPositionService(assets, tt.idAsset, tt.position)

			ids := make([]primitive.ObjectID, len(got))
			for i, asset := range got {
				ids[i] = asset.IDAsset
				if asset.Quantity != tt.wantQuantity[asset.IDAsset] {
					t.Errorf("quantity de %s = %v, se esperaba %v", asset.IDAsset.Hex(), asset.Quantity, tt.wantQuantity[asset.IDAsset])
				}
			}
			if !slices.Equal(ids, tt.wantAssets) {
				t.Errorf("assets = %v, se esperaba %v", ids, tt.wantAssets)
			}
		})
	}

	// La cartera recibida no se modifica y una cartera vacia nunca queda en nil
	if assets[0].Quantity != 1 || len(assets) != 2 {
		t.Errorf("la cartera original cambio: %+v", assets)
	}
	if empty := services.SetPortfolioAssetPositionService(nil, btc, nil); empty == nil {
		t.Error("se esperaba [] y no nil para que se guarde como arreglo vacio")
	}
}

// TestBacktestDatasetFileService no es paralela porque t.Setenv cambia la carpeta de los backtests
func TestBacktestDatasetFileService(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(cmm.BacktestDirEnv, dir)

	first := []byte("time,open,high,low,close\n1,1,1,1,1\n")
	second := []byte("time,open,high,low,close\n2,2,2,2,2\n")

	firstSha, err := services.SaveBacktestDatasetFileService(first)
	testutil.RequireEmptyError(t, err)
	if len(firstSha) != 64 {
		t.Fatalf("sha256 = %q, se esperaban 64 caracteres hexadecimales", firstSha)
	}

	// El mismo contenido da el mismo archivo y otro contenido no reemplaza al anterior
	again, err := services.SaveBacktestDatasetFileService(first)
	testutil.RequireEmptyError(t, err)
	secondSha, err := services.SaveBacktestDatasetFileService(second)
	testutil.RequireEmptyError(t, err)
	if again != firstSha || secondSha == firstSha {
		t.Fatalf("hashes = %s, %s, %s", firstSha, again, secondSha)
	}

	content, err := services.ReadBacktestDatasetFileService(firstSha)
	testutil.RequireEmptyError(t, err)
	if string(content) != string(first) {
		t.Errorf("contenido = %q, se esperaba el primer CSV", content)
	}

	entries, errDir := os.ReadDir(dir)
	if errDir != nil || len(entries) != 2 {
		t.Errorf("archivos en la carpeta = %d (%v), se esperaban 2 sin temporales", len(entries), errDir)
	}

	_, err = services.ReadBacktestDatasetFileService("../../etc/passwd")
	testutil.RequireTrackingCode(t, err, "SOPRE104")

	_, err = services.ReadBacktestDatasetFileService(strings.Repeat("a", 64))
	testutil.RequireTrackingCode(t, err, "SOPRE105")

	if errWrite := os.WriteFile(filepath.Join(dir, secondSha+".csv"), []byte("cambiado"), 0o600); errWrite != nil {
		t.Fatal(errWrite)
	}
	_, err = services.ReadBacktestDatasetFileService(secondSha)
	testutil.RequireTrackingCode(t, err, "SOPRE107")
}

func TestPineCodeSha256Service(t *testing.T) {
	t.Parallel()

	if got := services.PineCodeSha256Service(nil); got != nil {
		t.Errorf("hash sin pine_code = %v, se esperaba nil", *got)
	}

	code := "abc"
	got := services.PineCodeSha256Service(&code)
	want := "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got == nil || *got != want {
		t.Errorf("hash = %v, se esperaba %s", got, want)
	}
}

func TestNewWebhookConditionStatusService(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		current      string
		tagStatus    string
		wantStatus   *cmm.CatalogStatus
		wantTracking string
	}{
		{"inactiva pasa a activa", cmm.GenericStatusInactive.Tag, cmm.GenericStatusActive.Tag, &cmm.GenericStatusActive, ""},
		{"activa pasa a inactiva", cmm.GenericStatusActive.Tag, cmm.GenericStatusInactive.Tag, &cmm.GenericStatusInactive, ""},
		{"activa sigue activa", cmm.GenericStatusActive.Tag, cmm.GenericStatusActive.Tag, nil, ""},
		{"inactiva sigue inactiva", cmm.GenericStatusInactive.Tag, cmm.GenericStatusInactive.Tag, nil, ""},
		{"status no permitido", cmm.GenericStatusInactive.Tag, cmm.GenericStatusPendingForApprove.Tag, nil, "SOPRE115"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			condition := models.ConditionsModelType{TagStatus: tt.current}
			status, err := services.NewWebhookConditionStatusService(condition, tt.tagStatus)

			if tt.wantTracking != "" {
				testutil.RequireTrackingCode(t, err, tt.wantTracking)
				return
			}
			testutil.RequireEmptyError(t, err)

			if tt.wantStatus == nil {
				if status != nil {
					t.Fatalf("status = %+v, se esperaba nil", *status)
				}
				return
			}
			if status == nil || *status != *tt.wantStatus {
				t.Fatalf("status = %+v, se esperaba %+v", status, *tt.wantStatus)
			}
		})
	}
}

func TestWebhookConditionExpiresAtService(t *testing.T) {
	t.Parallel()

	executedAt := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	interval := 7200
	zero := 0

	if got := services.WebhookConditionExpiresAtService(models.ConditionsModelType{IntervalSeconds: &interval}, executedAt); got == nil || !got.Equal(executedAt.Add(2*time.Hour)) {
		t.Errorf("vencimiento = %v, se esperaba %v", got, executedAt.Add(2*time.Hour))
	}
	if got := services.WebhookConditionExpiresAtService(models.ConditionsModelType{}, executedAt); got != nil {
		t.Errorf("sin interval_seconds vencimiento = %v, se esperaba nil (no vence)", *got)
	}
	if got := services.WebhookConditionExpiresAtService(models.ConditionsModelType{IntervalSeconds: &zero}, executedAt); got != nil {
		t.Errorf("con interval_seconds 0 vencimiento = %v, se esperaba nil (no vence)", *got)
	}
}

// Pruebas con MongoDB: usan testutil.RequireMongo, no pueden ser paralelas porque comparten la base

// mongoOpportunity oportunidad con el status y la fecha de expiracion enviados
func mongoOpportunity(status cmm.CatalogStatus, expiration time.Time, logicalDelete bool) models.OpportunitiesModelType {
	return models.OpportunitiesModelType{
		ID:             primitive.NewObjectID(),
		IDTrigger:      primitive.NewObjectID(),
		IDStatus:       status.ID,
		TagStatus:      status.Tag,
		Status:         status.Name,
		ExpirationDate: expiration,
		LogicalDelete:  logicalDelete,
	}
}

func TestExpireOpportunitiesService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)

	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	ongoingExpired := mongoOpportunity(cmm.OpportunityStatusOngoing, now.Add(-time.Hour), false)
	ongoingExpiresNow := mongoOpportunity(cmm.OpportunityStatusOngoing, now, false)
	ongoingFuture := mongoOpportunity(cmm.OpportunityStatusOngoing, now.Add(time.Hour), false)
	activeExpired := mongoOpportunity(cmm.OpportunityStatusActive, now.Add(-time.Hour), false)
	deletedExpired := mongoOpportunity(cmm.OpportunityStatusOngoing, now.Add(-time.Hour), true)
	testutil.InsertDocuments(t, models.OpportunitiesModel, ongoingExpired, ongoingExpiresNow, ongoingFuture, activeExpired, deletedExpired)

	modified, err := services.ExpireOpportunitiesService(now)
	testutil.RequireEmptyError(t, err)
	if modified != 2 {
		t.Errorf("modificadas = %d, se esperaban 2", modified)
	}

	tests := []struct {
		name    string
		id      primitive.ObjectID
		wantTag string
	}{
		{"en curso vencida", ongoingExpired.ID, cmm.OpportunityStatusExpired.Tag},
		{"en curso que vence justo ahora", ongoingExpiresNow.ID, cmm.OpportunityStatusExpired.Tag},
		{"en curso sin vencer", ongoingFuture.ID, cmm.OpportunityStatusOngoing.Tag},
		{"activa vencida no se toca", activeExpired.ID, cmm.OpportunityStatusActive.Tag},
		{"borrada no se toca", deletedExpired.ID, cmm.OpportunityStatusOngoing.Tag},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got models.OpportunitiesModelType
			if err := models.OpportunitiesModel.FindOne(testutil.MongoContext(t), bson.M{"_id": tt.id}).Decode(&got); err != nil {
				t.Fatalf("no se encontro la oportunidad: %v", err)
			}
			if got.TagStatus != tt.wantTag {
				t.Errorf("tag_status = %s, se esperaba %s", got.TagStatus, tt.wantTag)
			}
			if tt.wantTag == cmm.OpportunityStatusExpired.Tag && (got.IDStatus != cmm.OpportunityStatusExpired.ID || !got.LastUpdatedAt.Equal(now)) {
				t.Errorf("id_status = %s y last_updated_at = %v, se esperaban %s y %v", got.IDStatus.Hex(), got.LastUpdatedAt, cmm.OpportunityStatusExpired.ID.Hex(), now)
			}
		})
	}
}

func TestDeletePortfolioService_Mongo(t *testing.T) {
	idOwner := primitive.NewObjectID()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	// seed inserta un portfolio del dueño con 2 transacciones y otro portfolio con 1 transaccion
	seed := func(t *testing.T) (models.PortfolioModelType, models.PortfolioModelType) {
		t.Helper()
		target := models.PortfolioModelType{ID: primitive.NewObjectID(), RecordOwnerData: models.RecordOwnerData{IDUser: idOwner}, Tag: "TARGET", Assets: []models.PortfolioAsset{}}
		other := models.PortfolioModelType{ID: primitive.NewObjectID(), RecordOwnerData: models.RecordOwnerData{IDUser: idOwner}, Tag: "OTHER", Assets: []models.PortfolioAsset{}}
		testutil.InsertDocuments(t, models.PortfolioModel, target, other)

		transactions := []any{}
		for _, idPortfolio := range []primitive.ObjectID{target.ID, target.ID, other.ID} {
			transaction := portfolioTx(primitive.NewObjectID(), cmm.CatalogStatus{Tag: "BUY"}, 1, 1, 100, 0)
			transaction.IDPortfolio = idPortfolio
			transactions = append(transactions, transaction)
		}
		testutil.InsertDocuments(t, models.PortfolioTransactionsModel, transactions...)
		return target, other
	}

	// countDeleted cuenta los documentos con borrado logico de la coleccion que cumplen el filtro
	countDeleted := func(t *testing.T, collection *mongo.Collection, filter bson.M) int64 {
		t.Helper()
		filter["logical_delete"] = true
		count, err := collection.CountDocuments(testutil.MongoContext(t), filter)
		if err != nil {
			t.Fatalf("no se pudo contar en %s: %v", collection.Name(), err)
		}
		return count
	}

	t.Run("borra el portfolio y solo sus transacciones", func(t *testing.T) {
		testutil.RequireMongo(t)
		target, other := seed(t)

		err := services.DeletePortfolioService(target.ID, idOwner, now)
		testutil.RequireEmptyError(t, err)

		if got := countDeleted(t, models.PortfolioModel, bson.M{"_id": target.ID}); got != 1 {
			t.Errorf("portfolio borrado = %d, se esperaba 1", got)
		}
		if got := countDeleted(t, models.PortfolioTransactionsModel, bson.M{"id_portfolio": target.ID}); got != 2 {
			t.Errorf("transacciones borradas del portfolio = %d, se esperaban 2", got)
		}
		if got := countDeleted(t, models.PortfolioModel, bson.M{"_id": other.ID}) + countDeleted(t, models.PortfolioTransactionsModel, bson.M{"id_portfolio": other.ID}); got != 0 {
			t.Errorf("documentos borrados del otro portfolio = %d, se esperaban 0", got)
		}
	})

	t.Run("de otro usuario no borra nada", func(t *testing.T) {
		testutil.RequireMongo(t)
		target, _ := seed(t)

		err := services.DeletePortfolioService(target.ID, primitive.NewObjectID(), now)
		testutil.RequireTrackingCode(t, err, "SOPRE085")

		if got := countDeleted(t, models.PortfolioModel, bson.M{}) + countDeleted(t, models.PortfolioTransactionsModel, bson.M{}); got != 0 {
			t.Errorf("documentos borrados = %d, se esperaban 0", got)
		}
	})
}

// opportunityCondition condicion embebida en una oportunidad con el status enviado
func opportunityCondition(idCondition primitive.ObjectID, status cmm.CatalogStatus) models.Condition {
	return models.Condition{IDCondition: idCondition, IDStatus: status.ID, TagStatus: status.Tag, Status: status.Name}
}

// requireOpportunityStatus detiene la prueba si la oportunidad no tiene el status esperado
func requireOpportunityStatus(t *testing.T, id primitive.ObjectID, want cmm.CatalogStatus) models.OpportunitiesModelType {
	t.Helper()
	got := testutil.FindByID[models.OpportunitiesModelType](t, models.OpportunitiesModel, id)
	if got.TagStatus != want.Tag || got.IDStatus != want.ID || got.Status != want.Name {
		t.Fatalf("status = %s (%s), se esperaba %s (%s)", got.TagStatus, got.IDStatus.Hex(), want.Tag, want.ID.Hex())
	}
	return got
}

func TestUpdateOpportunitiesConditionsStatusService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)

	idChanged := primitive.NewObjectID()
	idOther := primitive.NewObjectID()
	now := time.Now().UTC()
	conditions := func() []models.Condition {
		return []models.Condition{
			opportunityCondition(idOther, cmm.GenericStatusInactive),
			opportunityCondition(idChanged, cmm.GenericStatusInactive),
		}
	}

	ongoing := mongoOpportunity(cmm.OpportunityStatusOngoing, now.Add(time.Hour), false)
	ongoing.Conditions = conditions()
	active := mongoOpportunity(cmm.OpportunityStatusActive, now.Add(time.Hour), false)
	active.Conditions = conditions()
	deleted := mongoOpportunity(cmm.OpportunityStatusOngoing, now.Add(time.Hour), true)
	deleted.Conditions = conditions()
	testutil.InsertDocuments(t, models.OpportunitiesModel, ongoing, active, deleted)

	changes := []services.ConditionStatusChange{{IDCondition: idChanged, NewStatus: cmm.GenericStatusActive}}
	err := services.UpdateOpportunitiesConditionsStatusService(testutil.MongoContext(t), changes)
	testutil.RequireEmptyError(t, err)

	tests := []struct {
		name          string
		id            primitive.ObjectID
		wantChangedTo string
	}{
		{"en curso cambia solo esa condicion", ongoing.ID, cmm.GenericStatusActive.Tag},
		{"activa no se toca", active.ID, cmm.GenericStatusInactive.Tag},
		{"borrada no se toca", deleted.ID, cmm.GenericStatusInactive.Tag},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := testutil.FindByID[models.OpportunitiesModelType](t, models.OpportunitiesModel, tt.id)
			if got.Conditions[1].TagStatus != tt.wantChangedTo {
				t.Errorf("condicion cambiada = %s, se esperaba %s", got.Conditions[1].TagStatus, tt.wantChangedTo)
			}
			if got.Conditions[0].TagStatus != cmm.GenericStatusInactive.Tag {
				t.Errorf("la otra condicion = %s, no debia cambiar", got.Conditions[0].TagStatus)
			}
		})
	}
}

func TestActivateOpportunitiesService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)

	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	price := 101.5
	newOpportunity := func(status cmm.CatalogStatus, expiration time.Time, conditionStatuses ...cmm.CatalogStatus) models.OpportunitiesModelType {
		opportunity := mongoOpportunity(status, expiration, false)
		opportunity.Conditions = []models.Condition{}
		for _, conditionStatus := range conditionStatuses {
			opportunity.Conditions = append(opportunity.Conditions, opportunityCondition(primitive.NewObjectID(), conditionStatus))
		}
		return opportunity
	}

	completed := newOpportunity(cmm.OpportunityStatusOngoing, now.Add(time.Hour), cmm.GenericStatusActive, cmm.GenericStatusActive)
	oneInactive := newOpportunity(cmm.OpportunityStatusOngoing, now.Add(time.Hour), cmm.GenericStatusActive, cmm.GenericStatusInactive)
	withoutConditions := newOpportunity(cmm.OpportunityStatusOngoing, now.Add(time.Hour))
	expired := newOpportunity(cmm.OpportunityStatusOngoing, now, cmm.GenericStatusActive)
	canceled := newOpportunity(cmm.OpportunityStatusCanceled, now.Add(time.Hour), cmm.GenericStatusActive)
	testutil.InsertDocuments(t, models.OpportunitiesModel, completed, oneInactive, withoutConditions, expired, canceled)

	activations := []services.OpportunityActivation{}
	for _, id := range []primitive.ObjectID{completed.ID, oneInactive.ID, withoutConditions.ID, expired.ID, canceled.ID} {
		activations = append(activations, services.OpportunityActivation{IDOpportunity: id, PriceActiveOpportunity: &price})
	}

	modified, err := services.ActivateOpportunitiesService(activations, now)
	testutil.RequireEmptyError(t, err)
	if modified != 1 {
		t.Errorf("activadas = %d, se esperaba 1", modified)
	}

	got := requireOpportunityStatus(t, completed.ID, cmm.OpportunityStatusActive)
	if got.PriceActiveOportunity == nil || *got.PriceActiveOportunity != price {
		t.Errorf("price_active_opportunity = %v, se esperaba %v", got.PriceActiveOportunity, price)
	}

	tests := []struct {
		name string
		id   primitive.ObjectID
		want cmm.CatalogStatus
	}{
		{"una condicion inactiva", oneInactive.ID, cmm.OpportunityStatusOngoing},
		{"sin condiciones", withoutConditions.ID, cmm.OpportunityStatusOngoing},
		{"expirada", expired.ID, cmm.OpportunityStatusOngoing},
		{"cancelada", canceled.ID, cmm.OpportunityStatusCanceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			requireOpportunityStatus(t, tt.id, tt.want)
		})
	}
}

func TestFinishOpportunitiesService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)

	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	price := 120.0
	activeExpired := mongoOpportunity(cmm.OpportunityStatusActive, now.Add(-time.Hour), false)
	activeFuture := mongoOpportunity(cmm.OpportunityStatusActive, now.Add(time.Hour), false)
	ongoingExpired := mongoOpportunity(cmm.OpportunityStatusOngoing, now.Add(-time.Hour), false)
	testutil.InsertDocuments(t, models.OpportunitiesModel, activeExpired, activeFuture, ongoingExpired)

	finishes := []services.OpportunityFinish{
		{IDOpportunity: activeExpired.ID, PriceAchieved: &price},
		{IDOpportunity: activeFuture.ID, PriceAchieved: &price},
		{IDOpportunity: ongoingExpired.ID, PriceAchieved: &price},
	}
	modified, err := services.FinishOpportunitiesService(finishes, now)
	testutil.RequireEmptyError(t, err)
	if modified != 1 {
		t.Errorf("finalizadas = %d, se esperaba 1", modified)
	}

	got := requireOpportunityStatus(t, activeExpired.ID, cmm.OpportunityStatusFinished)
	if got.PriceAchieved == nil || *got.PriceAchieved != price {
		t.Errorf("price_achieved = %v, se esperaba %v", got.PriceAchieved, price)
	}
	requireOpportunityStatus(t, activeFuture.ID, cmm.OpportunityStatusActive)
	requireOpportunityStatus(t, ongoingExpired.ID, cmm.OpportunityStatusOngoing)
}

func TestCancelOpportunityService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	reason := models.CatalogsModelType{ID: cmm.CancelReasonDeleted.ID, Tag: cmm.CancelReasonDeleted.Tag, Name: cmm.CancelReasonDeleted.Name}

	tests := []struct {
		name     string
		status   cmm.CatalogStatus
		deleted  bool
		wantCode string
	}{
		{"en curso", cmm.OpportunityStatusOngoing, false, ""},
		{"activa", cmm.OpportunityStatusActive, false, ""},
		{"finalizada", cmm.OpportunityStatusFinished, false, "SOPRE049"},
		{"borrada", cmm.OpportunityStatusOngoing, true, "SOPRE049"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			opportunity := mongoOpportunity(tt.status, now.Add(time.Hour), tt.deleted)
			testutil.InsertDocuments(t, models.OpportunitiesModel, opportunity)

			err := services.CancelOpportunityService(opportunity.ID, reason, 99.5, now)
			if tt.wantCode != "" {
				testutil.RequireTrackingCode(t, err, tt.wantCode)
				requireOpportunityStatus(t, opportunity.ID, tt.status)
				return
			}

			testutil.RequireEmptyError(t, err)
			got := requireOpportunityStatus(t, opportunity.ID, cmm.OpportunityStatusCanceled)
			if got.IDCancel == nil || *got.IDCancel != reason.ID || got.PriceAchieved == nil || *got.PriceAchieved != 99.5 {
				t.Errorf("id_cancel = %v y price_achieved = %v, se esperaban %s y 99.5", got.IDCancel, got.PriceAchieved, reason.ID.Hex())
			}
		})
	}
}

// mongoTrigger trigger como documento (las condiciones del trigger son un tipo no exportado del modelo)
func mongoTrigger(id primitive.ObjectID, tag string, status cmm.CatalogStatus, root *primitive.ObjectID, deleted bool, idConditions ...primitive.ObjectID) bson.M {
	conditions := bson.A{}
	for _, idCondition := range idConditions {
		conditions = append(conditions, bson.M{"id_condition": idCondition})
	}
	return bson.M{
		"_id":               id,
		"tag":               tag,
		"id_status":         status.ID,
		"tag_status":        status.Tag,
		"status":            status.Name,
		"conditions":        conditions,
		"id_reference_root": root,
		"logical_delete":    deleted,
	}
}

// requireTriggerStatus detiene la prueba si el trigger no tiene el status y el borrado logico esperados
func requireTriggerStatus(t *testing.T, id primitive.ObjectID, want cmm.CatalogStatus, wantDeleted bool) {
	t.Helper()
	got := testutil.FindByID[models.TriggersModelType](t, models.TriggersModel, id)
	if got.TagStatus != want.Tag || got.LogicalDelete != wantDeleted {
		t.Fatalf("trigger status = %s y logical_delete = %v, se esperaban %s y %v", got.TagStatus, got.LogicalDelete, want.Tag, wantDeleted)
	}
}

func TestReplaceTriggerService_Mongo(t *testing.T) {
	// Indice unico de tag entre los triggers vigentes, el que hace fallar el insert con SOPRE045
	uniqueTag := mongo.IndexModel{
		Keys:    bson.D{{Key: "tag", Value: 1}},
		Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.M{"logical_delete": false}),
	}
	newVersion := func(previous primitive.ObjectID, tag string) models.TriggersModelType {
		return models.TriggersModelType{
			ID:              primitive.NewObjectID(),
			Tag:             tag,
			TagStatus:       cmm.GenericStatusActive.Tag,
			IdReference:     &previous,
			IdReferenceRoot: &previous,
		}
	}

	t.Run("borra el anterior e inserta el nuevo", func(t *testing.T) {
		testutil.RequireMongo(t)
		testutil.CreateIndex(t, models.TriggersModel, uniqueTag)
		idPrevious := primitive.NewObjectID()
		testutil.InsertDocuments(t, models.TriggersModel, mongoTrigger(idPrevious, "BTC-LONG", cmm.GenericStatusActive, nil, false))

		trigger := newVersion(idPrevious, "BTC-LONG")
		id, err := services.ReplaceTriggerService(idPrevious, trigger)
		testutil.RequireEmptyError(t, err)
		if id != trigger.ID.Hex() {
			t.Errorf("id = %s, se esperaba %s", id, trigger.ID.Hex())
		}

		requireTriggerStatus(t, idPrevious, cmm.GenericStatusInactive, true)
		requireTriggerStatus(t, trigger.ID, cmm.GenericStatusActive, false)
	})

	t.Run("anterior ya reemplazado no inserta", func(t *testing.T) {
		testutil.RequireMongo(t)
		idPrevious := primitive.NewObjectID()
		testutil.InsertDocuments(t, models.TriggersModel, mongoTrigger(idPrevious, "BTC-LONG", cmm.GenericStatusInactive, nil, true))

		trigger := newVersion(idPrevious, "BTC-LONG")
		_, err := services.ReplaceTriggerService(idPrevious, trigger)
		testutil.RequireTrackingCode(t, err, "SOPRE044")
		if got := testutil.CountDocuments(t, models.TriggersModel, bson.M{"_id": trigger.ID}); got != 0 {
			t.Errorf("triggers nuevos = %d, se esperaba 0", got)
		}
	})

	t.Run("tag duplicado hace rollback del borrado", func(t *testing.T) {
		testutil.RequireMongo(t)
		testutil.CreateIndex(t, models.TriggersModel, uniqueTag)
		idPrevious := primitive.NewObjectID()
		testutil.InsertDocuments(t, models.TriggersModel,
			mongoTrigger(idPrevious, "BTC-LONG", cmm.GenericStatusActive, nil, false),
			mongoTrigger(primitive.NewObjectID(), "ETH-LONG", cmm.GenericStatusActive, nil, false),
		)

		_, err := services.ReplaceTriggerService(idPrevious, newVersion(idPrevious, "ETH-LONG"))
		testutil.RequireTrackingCode(t, err, "SOPRE045")
		requireTriggerStatus(t, idPrevious, cmm.GenericStatusActive, false)
	})
}

// mongoCondition condicion con el status enviado
func mongoCondition(status cmm.CatalogStatus) models.ConditionsModelType {
	return models.ConditionsModelType{
		ID:        primitive.NewObjectID(),
		IDStatus:  status.ID,
		TagStatus: status.Tag,
		Status:    status.Name,
	}
}

// requireConditionStatus detiene la prueba si la condicion no tiene el status esperado
func requireConditionStatus(t *testing.T, id primitive.ObjectID, want cmm.CatalogStatus) models.ConditionsModelType {
	t.Helper()
	got := testutil.FindByID[models.ConditionsModelType](t, models.ConditionsModel, id)
	if got.TagStatus != want.Tag || got.IDStatus != want.ID {
		t.Fatalf("condicion status = %s, se esperaba %s", got.TagStatus, want.Tag)
	}
	return got
}

// requireRunReviews detiene la prueba si la corrida no tiene exactamente las revisiones de esas entidades
func requireRunReviews(t *testing.T, idRun primitive.ObjectID, wantEntities ...primitive.ObjectID) {
	t.Helper()
	run := testutil.FindByID[models.AgentRunsModelType](t, models.AgentRunsModel, idRun)
	if len(run.Reviews) != len(wantEntities) {
		t.Fatalf("revisiones = %d, se esperaban %d", len(run.Reviews), len(wantEntities))
	}
	for i, want := range wantEntities {
		if run.Reviews[i].IDEntity != want {
			t.Errorf("revision %d es de %s, se esperaba %s", i, run.Reviews[i].IDEntity.Hex(), want.Hex())
		}
	}
}

func TestReviewConditionService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		status     cmm.CatalogStatus
		approve    bool
		wantStatus cmm.CatalogStatus
		wantCode   string
	}{
		{"aprobada queda inactiva", cmm.GenericStatusPendingForApprove, true, cmm.GenericStatusInactive, ""},
		{"rechazada queda no aprobada", cmm.GenericStatusPendingForApprove, false, cmm.GenericStatusNotApproved, ""},
		{"ya revisada", cmm.GenericStatusInactive, true, cmm.GenericStatusInactive, "SOPRE067"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			condition := mongoCondition(tt.status)
			run := models.AgentRunsModelType{ID: primitive.NewObjectID(), IDConditions: []primitive.ObjectID{condition.ID}, Reviews: []models.AgentRunReview{}}
			testutil.InsertDocuments(t, models.ConditionsModel, condition)
			testutil.InsertDocuments(t, models.AgentRunsModel, run)

			review := models.AgentRunReview{Entity: "CONDITION", IDEntity: condition.ID, Decision: "REJECT", Comment: "motivo", ReviewedAt: now}
			err := services.ReviewConditionService(condition.ID, tt.approve, review, now)
			if tt.wantCode != "" {
				testutil.RequireTrackingCode(t, err, tt.wantCode)
				requireConditionStatus(t, condition.ID, tt.wantStatus)
				requireRunReviews(t, run.ID)
				return
			}

			testutil.RequireEmptyError(t, err)
			got := requireConditionStatus(t, condition.ID, tt.wantStatus)
			if got.NextExecutionAt == nil || !got.NextExecutionAt.Equal(now) {
				t.Errorf("next_execution_at = %v, se esperaba %v", got.NextExecutionAt, now)
			}
			requireRunReviews(t, run.ID, condition.ID)
		})
	}
}

func TestReviewTriggerService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name                 string
		status               cmm.CatalogStatus
		approve              bool
		wantTrigger          cmm.CatalogStatus
		wantPendingCondition cmm.CatalogStatus
		wantCode             string
	}{
		{"aprobado aprueba sus condiciones pendientes", cmm.GenericStatusPendingForApprove, true, cmm.GenericStatusActive, cmm.GenericStatusInactive, ""},
		{"rechazado no toca sus condiciones", cmm.GenericStatusPendingForApprove, false, cmm.GenericStatusNotApproved, cmm.GenericStatusPendingForApprove, ""},
		// El super usuario puede revisarlo antes del veredicto del Financial Judge
		{"aprobado antes del agente financiero", cmm.GenericStatusPendingFinancialAgent, true, cmm.GenericStatusActive, cmm.GenericStatusInactive, ""},
		{"rechazado antes del agente financiero", cmm.GenericStatusPendingFinancialAgent, false, cmm.GenericStatusNotApproved, cmm.GenericStatusPendingForApprove, ""},
		{"ya revisado", cmm.GenericStatusActive, true, cmm.GenericStatusActive, cmm.GenericStatusPendingForApprove, "SOPRE070"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			pending := mongoCondition(cmm.GenericStatusPendingForApprove)
			rejected := mongoCondition(cmm.GenericStatusNotApproved)
			testutil.InsertDocuments(t, models.ConditionsModel, pending, rejected)
			idTrigger := primitive.NewObjectID()
			testutil.InsertDocuments(t, models.TriggersModel, mongoTrigger(idTrigger, "BTC-LONG", tt.status, nil, false, pending.ID, rejected.ID))
			run := models.AgentRunsModelType{ID: primitive.NewObjectID(), IDTrigger: &idTrigger, Reviews: []models.AgentRunReview{}}
			testutil.InsertDocuments(t, models.AgentRunsModel, run)

			review := models.AgentRunReview{Entity: "TRIGGER", IDEntity: idTrigger, Decision: "APPROVE", ReviewedAt: now}
			err := services.ReviewTriggerService(idTrigger, tt.approve, []primitive.ObjectID{pending.ID, rejected.ID}, review, now)
			if tt.wantCode != "" {
				testutil.RequireTrackingCode(t, err, tt.wantCode)
				requireRunReviews(t, run.ID)
			} else {
				testutil.RequireEmptyError(t, err)
				requireRunReviews(t, run.ID, idTrigger)
			}

			requireTriggerStatus(t, idTrigger, tt.wantTrigger, false)
			requireConditionStatus(t, pending.ID, tt.wantPendingCondition)
			// Una condicion rechazada nunca se aprueba con el trigger
			requireConditionStatus(t, rejected.ID, cmm.GenericStatusNotApproved)
		})
	}
}

func TestReviewAgentProposalService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		status     cmm.CatalogStatus
		approve    bool
		wantStatus cmm.CatalogStatus
		wantCode   string
	}{
		{"aprobada", cmm.AgentProposalStatusPending, true, cmm.AgentProposalStatusApproved, ""},
		{"rechazada", cmm.AgentProposalStatusPending, false, cmm.AgentProposalStatusRejected, ""},
		{"ya revisada", cmm.AgentProposalStatusApproved, false, cmm.AgentProposalStatusApproved, "SOPRE147"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			proposal := models.AgentProposalsModelType{ID: primitive.NewObjectID(), IDStatus: tt.status.ID, TagStatus: tt.status.Tag}
			testutil.InsertDocuments(t, models.AgentProposalsModel, proposal)

			err := services.ReviewAgentProposalService(proposal.ID, tt.approve, "comentario", now)
			got := testutil.FindByID[models.AgentProposalsModelType](t, models.AgentProposalsModel, proposal.ID)
			if got.TagStatus != tt.wantStatus.Tag {
				t.Errorf("status = %s, se esperaba %s", got.TagStatus, tt.wantStatus.Tag)
			}
			if tt.wantCode != "" {
				testutil.RequireTrackingCode(t, err, tt.wantCode)
				return
			}

			testutil.RequireEmptyError(t, err)
			if got.ReviewComment == nil || *got.ReviewComment != "comentario" || got.ReviewedAt == nil || !got.ReviewedAt.Equal(now) {
				t.Errorf("review_comment = %v y reviewed_at = %v, se esperaban \"comentario\" y %v", got.ReviewComment, got.ReviewedAt, now)
			}
		})
	}
}

func TestClaimAgentThesesService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 20, 0, 0, 0, time.UTC)
	thesis := func(status cmm.CatalogStatus, createdDate time.Time, claimedAt *time.Time, deleted bool) models.AgentThesesModelType {
		return models.AgentThesesModelType{
			ID:            primitive.NewObjectID(),
			IDStatus:      status.ID,
			TagStatus:     status.Tag,
			ClaimedAt:     claimedAt,
			CreatedDate:   createdDate,
			LogicalDelete: deleted,
		}
	}

	t.Run("toma las mas antiguas hasta el maximo por corrida", func(t *testing.T) {
		testutil.RequireMongo(t)
		total := cmm.AgentThesesPerRun + 2
		theses := make([]models.AgentThesesModelType, total)
		documents := make([]any, 0, total)
		for i := range total {
			theses[i] = thesis(cmm.AgentThesisStatusPending, now.AddDate(0, 0, -total+i), nil, false)
		}
		// Se insertan en desorden: el orden lo da created_date
		for i := total - 1; i >= 0; i-- {
			documents = append(documents, theses[i])
		}
		testutil.InsertDocuments(t, models.AgentThesesModel, documents...)

		claimed, err := services.ClaimAgentThesesService(now)
		testutil.RequireEmptyError(t, err)
		if len(claimed) != cmm.AgentThesesPerRun {
			t.Fatalf("tomadas = %d, se esperaban %d", len(claimed), cmm.AgentThesesPerRun)
		}
		for i, got := range claimed {
			if got.ID != theses[i].ID {
				t.Errorf("tesis %d = %s, se esperaba %s (FIFO por created_date)", i, got.ID.Hex(), theses[i].ID.Hex())
			}
			if got.TagStatus != cmm.AgentThesisStatusProcessing.Tag || got.ClaimedAt == nil || !got.ClaimedAt.Equal(now) {
				t.Errorf("tesis %d status = %s y claimed_at = %v, se esperaban %s y %v", i, got.TagStatus, got.ClaimedAt, cmm.AgentThesisStatusProcessing.Tag, now)
			}
		}
		pending := testutil.CountDocuments(t, models.AgentThesesModel, bson.M{"tag_status": cmm.AgentThesisStatusPending.Tag})
		if pending != 2 {
			t.Errorf("pendientes = %d, se esperaban 2", pending)
		}
	})

	t.Run("retoma solo las procesando vencidas", func(t *testing.T) {
		testutil.RequireMongo(t)
		staleClaim := now.Add(-cmm.AgentThesisClaimTimeout - time.Minute)
		recentClaim := now.Add(-time.Hour)
		stale := thesis(cmm.AgentThesisStatusProcessing, now.AddDate(0, 0, -5), &staleClaim, false)
		testutil.InsertDocuments(t, models.AgentThesesModel,
			stale,
			thesis(cmm.AgentThesisStatusProcessing, now.AddDate(0, 0, -4), &recentClaim, false),
			thesis(cmm.AgentThesisStatusProcessed, now.AddDate(0, 0, -3), nil, false),
			thesis(cmm.AgentThesisStatusPending, now.AddDate(0, 0, -2), nil, true),
		)

		claimed, err := services.ClaimAgentThesesService(now)
		testutil.RequireEmptyError(t, err)
		if len(claimed) != 1 || claimed[0].ID != stale.ID {
			t.Fatalf("tomadas = %d, se esperaba solo la vencida %s", len(claimed), stale.ID.Hex())
		}
	})
}

// opportunityOf oportunidad del trigger con el status y las condiciones enviadas
func opportunityOf(idTrigger primitive.ObjectID, status cmm.CatalogStatus, idConditions ...primitive.ObjectID) models.OpportunitiesModelType {
	opportunity := mongoOpportunity(status, time.Now().UTC().Add(time.Hour), false)
	opportunity.IDTrigger = idTrigger
	opportunity.Conditions = []models.Condition{}
	for _, idCondition := range idConditions {
		opportunity.Conditions = append(opportunity.Conditions, opportunityCondition(idCondition, cmm.GenericStatusActive))
	}
	return opportunity
}

// requireCanceledByDelete detiene la prueba si la oportunidad no quedo cancelada por CANCEL-DELETED
func requireCanceledByDelete(t *testing.T, id primitive.ObjectID) {
	t.Helper()
	got := requireOpportunityStatus(t, id, cmm.OpportunityStatusCanceled)
	if got.IDCancel == nil || *got.IDCancel != cmm.CancelReasonDeleted.ID {
		t.Errorf("id_cancel = %v, se esperaba %s", got.IDCancel, cmm.CancelReasonDeleted.ID.Hex())
	}
}

func TestDeleteConditionService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	t.Run("cascada a triggers y oportunidades", func(t *testing.T) {
		testutil.RequireMongo(t)
		condition := mongoCondition(cmm.GenericStatusActive)
		testutil.InsertDocuments(t, models.ConditionsModel, condition)

		// oldVersion fue reemplazado por current (misma cadena); pending y unrelated no se tocan
		idOldVersion, idCurrent, idPending, idUnrelated := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
		testutil.InsertDocuments(t, models.TriggersModel,
			mongoTrigger(idOldVersion, "BTC-LONG", cmm.GenericStatusInactive, nil, true, condition.ID),
			mongoTrigger(idCurrent, "BTC-LONG", cmm.GenericStatusActive, &idOldVersion, false, condition.ID),
			mongoTrigger(idPending, "BTC-PENDING", cmm.GenericStatusPendingForApprove, nil, false, condition.ID),
			mongoTrigger(idUnrelated, "ETH-LONG", cmm.GenericStatusActive, nil, false),
		)

		withCondition := opportunityOf(primitive.NewObjectID(), cmm.OpportunityStatusOngoing, condition.ID)
		ofOldVersion := opportunityOf(idOldVersion, cmm.OpportunityStatusOngoing)
		activeOfCurrent := opportunityOf(idCurrent, cmm.OpportunityStatusActive, condition.ID)
		ofUnrelated := opportunityOf(idUnrelated, cmm.OpportunityStatusOngoing)
		testutil.InsertDocuments(t, models.OpportunitiesModel, withCondition, ofOldVersion, activeOfCurrent, ofUnrelated)

		cascade, err := services.DeleteConditionService(condition.ID, now)
		testutil.RequireEmptyError(t, err)
		if cascade.DeadTriggers != 1 || cascade.CanceledOpportunities != 2 {
			t.Errorf("cascada = %+v, se esperaban 1 trigger y 2 oportunidades", cascade)
		}

		requireConditionStatus(t, condition.ID, cmm.GenericStatusDead)
		requireTriggerStatus(t, idCurrent, cmm.GenericStatusDead, false)
		requireTriggerStatus(t, idOldVersion, cmm.GenericStatusInactive, true)
		requireTriggerStatus(t, idPending, cmm.GenericStatusPendingForApprove, false)
		requireTriggerStatus(t, idUnrelated, cmm.GenericStatusActive, false)
		requireCanceledByDelete(t, withCondition.ID)
		requireCanceledByDelete(t, ofOldVersion.ID)
		requireOpportunityStatus(t, activeOfCurrent.ID, cmm.OpportunityStatusActive)
		requireOpportunityStatus(t, ofUnrelated.ID, cmm.OpportunityStatusOngoing)
	})

	t.Run("ya eliminada no cancela nada", func(t *testing.T) {
		testutil.RequireMongo(t)
		condition := mongoCondition(cmm.GenericStatusDead)
		testutil.InsertDocuments(t, models.ConditionsModel, condition)
		opportunity := opportunityOf(primitive.NewObjectID(), cmm.OpportunityStatusOngoing, condition.ID)
		testutil.InsertDocuments(t, models.OpportunitiesModel, opportunity)

		_, err := services.DeleteConditionService(condition.ID, now)
		testutil.RequireTrackingCode(t, err, "SOPRE128")
		requireOpportunityStatus(t, opportunity.ID, cmm.OpportunityStatusOngoing)
	})
}

func TestDeleteTriggerService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	t.Run("cancela las oportunidades en curso de toda la cadena", func(t *testing.T) {
		testutil.RequireMongo(t)
		idOldVersion, idCurrent, idOther := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
		testutil.InsertDocuments(t, models.TriggersModel,
			mongoTrigger(idOldVersion, "BTC-LONG", cmm.GenericStatusInactive, nil, true),
			mongoTrigger(idCurrent, "BTC-LONG", cmm.GenericStatusActive, &idOldVersion, false),
			mongoTrigger(idOther, "ETH-LONG", cmm.GenericStatusActive, nil, false),
		)
		ofOldVersion := opportunityOf(idOldVersion, cmm.OpportunityStatusOngoing)
		ofCurrent := opportunityOf(idCurrent, cmm.OpportunityStatusOngoing)
		activeOfCurrent := opportunityOf(idCurrent, cmm.OpportunityStatusActive)
		ofOther := opportunityOf(idOther, cmm.OpportunityStatusOngoing)
		testutil.InsertDocuments(t, models.OpportunitiesModel, ofOldVersion, ofCurrent, activeOfCurrent, ofOther)

		trigger := testutil.FindByID[models.TriggersModelType](t, models.TriggersModel, idCurrent)
		cascade, err := services.DeleteTriggerService(trigger, now)
		testutil.RequireEmptyError(t, err)
		if cascade.DeadTriggers != 1 || cascade.CanceledOpportunities != 2 {
			t.Errorf("cascada = %+v, se esperaban 1 trigger y 2 oportunidades", cascade)
		}

		requireTriggerStatus(t, idCurrent, cmm.GenericStatusDead, false)
		requireTriggerStatus(t, idOther, cmm.GenericStatusActive, false)
		requireCanceledByDelete(t, ofOldVersion.ID)
		requireCanceledByDelete(t, ofCurrent.ID)
		requireOpportunityStatus(t, activeOfCurrent.ID, cmm.OpportunityStatusActive)
		requireOpportunityStatus(t, ofOther.ID, cmm.OpportunityStatusOngoing)
	})

	t.Run("pendiente de aprobacion no se elimina", func(t *testing.T) {
		testutil.RequireMongo(t)
		idTrigger := primitive.NewObjectID()
		testutil.InsertDocuments(t, models.TriggersModel, mongoTrigger(idTrigger, "BTC-LONG", cmm.GenericStatusPendingForApprove, nil, false))
		opportunity := opportunityOf(idTrigger, cmm.OpportunityStatusOngoing)
		testutil.InsertDocuments(t, models.OpportunitiesModel, opportunity)

		trigger := testutil.FindByID[models.TriggersModelType](t, models.TriggersModel, idTrigger)
		_, err := services.DeleteTriggerService(trigger, now)
		testutil.RequireTrackingCode(t, err, "SOPRE135")
		requireTriggerStatus(t, idTrigger, cmm.GenericStatusPendingForApprove, false)
		requireOpportunityStatus(t, opportunity.ID, cmm.OpportunityStatusOngoing)
	})
}

func TestReviveConditionService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name          string
		status        cmm.CatalogStatus
		webhookOnly   bool
		wantNextRunAt bool
		wantCode      string
	}{
		{"de cronjob se evalua en el siguiente ciclo", cmm.GenericStatusDead, false, true, ""},
		{"de webhook queda sin vencimiento", cmm.GenericStatusDead, true, false, ""},
		{"no eliminada", cmm.GenericStatusActive, false, false, "SOPRE138"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			condition := mongoCondition(tt.status)
			condition.IsWebhookOnly = tt.webhookOnly
			condition.IsProcessing = true
			condition.FailedAttempts = 3
			testutil.InsertDocuments(t, models.ConditionsModel, condition)

			err := services.ReviveConditionService(condition, now)
			if tt.wantCode != "" {
				testutil.RequireTrackingCode(t, err, tt.wantCode)
				requireConditionStatus(t, condition.ID, tt.status)
				return
			}

			testutil.RequireEmptyError(t, err)
			got := requireConditionStatus(t, condition.ID, cmm.GenericStatusInactive)
			if got.IsProcessing || got.FailedAttempts != 0 {
				t.Errorf("is_processing = %v y failed_attempts = %d, se esperaban false y 0", got.IsProcessing, got.FailedAttempts)
			}
			if gotNext := got.NextExecutionAt != nil && got.NextExecutionAt.Equal(now); gotNext != tt.wantNextRunAt {
				t.Errorf("next_execution_at = %v, se esperaba ahora: %v", got.NextExecutionAt, tt.wantNextRunAt)
			}
			if !tt.wantNextRunAt && got.NextExecutionAt != nil {
				t.Errorf("next_execution_at = %v, se esperaba nil", got.NextExecutionAt)
			}
		})
	}
}

func TestReviveTriggerService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name     string
		status   cmm.CatalogStatus
		want     cmm.CatalogStatus
		wantCode string
	}{
		{"eliminado vuelve a activo", cmm.GenericStatusDead, cmm.GenericStatusActive, ""},
		{"no eliminado", cmm.GenericStatusInactive, cmm.GenericStatusInactive, "SOPRE140"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testutil.RequireMongo(t)
			idTrigger := primitive.NewObjectID()
			testutil.InsertDocuments(t, models.TriggersModel, mongoTrigger(idTrigger, "BTC-LONG", tt.status, nil, false))

			err := services.ReviveTriggerService(idTrigger, now)
			if tt.wantCode != "" {
				testutil.RequireTrackingCode(t, err, tt.wantCode)
			} else {
				testutil.RequireEmptyError(t, err)
			}
			requireTriggerStatus(t, idTrigger, tt.want, false)
		})
	}
}

// insertPortfolio inserta un portfolio vacio y retorna su id
func insertPortfolio(t *testing.T) primitive.ObjectID {
	t.Helper()
	portfolio := models.PortfolioModelType{ID: primitive.NewObjectID(), RecordOwnerData: models.RecordOwnerData{IDUser: primitive.NewObjectID()}, Assets: []models.PortfolioAsset{}}
	testutil.InsertDocuments(t, models.PortfolioModel, portfolio)
	return portfolio.ID
}

// portfolioQuantities cantidad de cada asset en la cartera guardada del portfolio
func portfolioQuantities(t *testing.T, idPortfolio primitive.ObjectID) map[primitive.ObjectID]float64 {
	t.Helper()
	portfolio := testutil.FindByID[models.PortfolioModelType](t, models.PortfolioModel, idPortfolio)
	quantities := map[primitive.ObjectID]float64{}
	for _, asset := range portfolio.Assets {
		quantities[asset.IDAsset] = asset.Quantity
	}
	return quantities
}

// portfolioMongoTx transaccion del portfolio sobre el asset (nil para depositos y retiros)
func portfolioMongoTx(idPortfolio primitive.ObjectID, idAsset *primitive.ObjectID, status cmm.CatalogStatus, day int, quantity float64) models.PortfolioTransactionsModelType {
	transaction := portfolioTx(primitive.NewObjectID(), status, day, quantity, quantity*100, 0)
	transaction.IDPortfolio = idPortfolio
	transaction.IDAsset = idAsset
	return transaction
}

// createPortfolioTx crea la transaccion con el servicio y detiene la prueba si falla
func createPortfolioTx(t *testing.T, transaction models.PortfolioTransactionsModelType) {
	t.Helper()
	_, err := services.CreatePortfolioTransactionService(transaction)
	testutil.RequireEmptyError(t, err)
}

func TestCreatePortfolioTransactionService_Mongo(t *testing.T) {
	idAsset := primitive.NewObjectID()

	t.Run("compras y ventas actualizan la cartera", func(t *testing.T) {
		testutil.RequireMongo(t)
		idPortfolio := insertPortfolio(t)
		createPortfolioTx(t, portfolioMongoTx(idPortfolio, &idAsset, cmm.TransactionTypeBuy, 1, 3))
		createPortfolioTx(t, portfolioMongoTx(idPortfolio, &idAsset, cmm.TransactionTypeSell, 2, 1))

		if got := portfolioQuantities(t, idPortfolio)[idAsset]; got != 2 {
			t.Errorf("cantidad = %v, se esperaba 2", got)
		}
	})

	t.Run("deposito no mueve la cartera", func(t *testing.T) {
		testutil.RequireMongo(t)
		idPortfolio := insertPortfolio(t)
		createPortfolioTx(t, portfolioMongoTx(idPortfolio, nil, cmm.TransactionTypeDeposit, 1, 10))

		if got := portfolioQuantities(t, idPortfolio); len(got) != 0 {
			t.Errorf("cartera = %v, se esperaba vacia", got)
		}
		if got := testutil.CountDocuments(t, models.PortfolioTransactionsModel, bson.M{"id_portfolio": idPortfolio}); got != 1 {
			t.Errorf("transacciones = %d, se esperaba 1", got)
		}
	})

	t.Run("venta mayor a lo disponible hace rollback", func(t *testing.T) {
		testutil.RequireMongo(t)
		idPortfolio := insertPortfolio(t)
		createPortfolioTx(t, portfolioMongoTx(idPortfolio, &idAsset, cmm.TransactionTypeBuy, 1, 1))

		sell := portfolioMongoTx(idPortfolio, &idAsset, cmm.TransactionTypeSell, 2, 5)
		_, err := services.CreatePortfolioTransactionService(sell)
		testutil.RequireTrackingCode(t, err, "SOPRE073")

		if got := testutil.CountDocuments(t, models.PortfolioTransactionsModel, bson.M{"_id": sell.ID}); got != 0 {
			t.Errorf("la venta quedo guardada (%d), se esperaba rollback", got)
		}
		if got := portfolioQuantities(t, idPortfolio)[idAsset]; got != 1 {
			t.Errorf("cantidad = %v, se esperaba 1", got)
		}
	})
}

func TestReplacePortfolioTransactionService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	idPortfolio := insertPortfolio(t)
	idAssetA, idAssetB := primitive.NewObjectID(), primitive.NewObjectID()
	previous := portfolioMongoTx(idPortfolio, &idAssetA, cmm.TransactionTypeBuy, 1, 2)
	createPortfolioTx(t, previous)

	// Cambia de asset: el anterior sale de la cartera y entra el nuevo
	updated := previous
	updated.IDAsset = &idAssetB
	err := services.ReplacePortfolioTransactionService(previous, updated)
	testutil.RequireEmptyError(t, err)

	got := portfolioQuantities(t, idPortfolio)
	if _, ok := got[idAssetA]; ok || got[idAssetB] != 2 {
		t.Errorf("cartera = %v, se esperaba solo %s con 2", got, idAssetB.Hex())
	}
}

func TestDeletePortfolioTransactionService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	idAsset := primitive.NewObjectID()

	t.Run("borrar la unica compra saca el asset", func(t *testing.T) {
		testutil.RequireMongo(t)
		idPortfolio := insertPortfolio(t)
		buy := portfolioMongoTx(idPortfolio, &idAsset, cmm.TransactionTypeBuy, 1, 2)
		createPortfolioTx(t, buy)

		err := services.DeletePortfolioTransactionService(buy, now)
		testutil.RequireEmptyError(t, err)
		if got := portfolioQuantities(t, idPortfolio); len(got) != 0 {
			t.Errorf("cartera = %v, se esperaba vacia", got)
		}
	})

	t.Run("compra con una venta posterior no se borra", func(t *testing.T) {
		testutil.RequireMongo(t)
		idPortfolio := insertPortfolio(t)
		buy := portfolioMongoTx(idPortfolio, &idAsset, cmm.TransactionTypeBuy, 1, 2)
		createPortfolioTx(t, buy)
		createPortfolioTx(t, portfolioMongoTx(idPortfolio, &idAsset, cmm.TransactionTypeSell, 2, 1))

		err := services.DeletePortfolioTransactionService(buy, now)
		testutil.RequireTrackingCode(t, err, "SOPRE073")
		if got := testutil.CountDocuments(t, models.PortfolioTransactionsModel, bson.M{"_id": buy.ID, "logical_delete": false}); got != 1 {
			t.Errorf("la compra quedo borrada, se esperaba rollback")
		}
		if got := portfolioQuantities(t, idPortfolio)[idAsset]; got != 1 {
			t.Errorf("cantidad = %v, se esperaba 1", got)
		}
	})
}

// agentBacktestFixture dataset y trigger de agente del mismo asset y temporalidad, listos para encolar
func agentBacktestFixture() (models.BacktestDatasetsModelType, models.TriggersModelType) {
	idAsset := primitive.NewObjectID()
	idTimeframe := primitive.NewObjectID()
	dataset := models.BacktestDatasetsModelType{
		ID: primitive.NewObjectID(), IDAsset: idAsset, TagAsset: "BTC", IDCandlestickTimeframe: idTimeframe,
		TagCandlestickTimeframe: "1-DAY", FileSha256: "sha-actual",
	}
	code := "//@version=6\nindicator(\"x\")"
	trigger := models.TriggersModelType{
		ID: primitive.NewObjectID(), Tag: "BTC-AGENTE", IDAsset: idAsset, TagAsset: "BTC", IDCandlestickTimeframe: idTimeframe,
		TagCandlestickTimeframe: "1-DAY", TagAction: cmm.ActionTagBuy, MaxCandlestickQty: 5, PineCode: &code,
		IDStatus: cmm.GenericStatusPendingFinancialAgent.ID, TagStatus: cmm.GenericStatusPendingFinancialAgent.Tag,
	}
	return dataset, trigger
}

// backtestRunOf corrida del trigger con el status y el archivo dados
func backtestRunOf(trigger models.TriggersModelType, status cmm.CatalogStatus, datasetSha256 string) models.BacktestRunsModelType {
	return models.BacktestRunsModelType{
		ID: primitive.NewObjectID(), IDTrigger: trigger.ID, TagStatus: status.Tag, DatasetSha256: datasetSha256,
		Conditions: []models.BacktestRunCondition{}, Trades: []models.BacktestTrade{},
	}
}

func TestQueueAgentTriggerBacktestService_Mongo(t *testing.T) {
	owner := models.RecordOwnerData{IDUser: primitive.NewObjectID(), TagTypePrivilege: cmm.UserPrivilegeAgent.Tag}

	t.Run("con dataset encola la corrida", func(t *testing.T) {
		testutil.RequireMongo(t)
		dataset, trigger := agentBacktestFixture()
		testutil.InsertDocuments(t, models.BacktestDatasetsModel, dataset)

		idRun, err := services.QueueAgentTriggerBacktestService(trigger, owner)
		testutil.RequireEmptyError(t, err)
		idRunObject, errParse := cmm.ParseHexToObjectId(idRun)
		testutil.RequireEmptyError(t, errParse)

		run := testutil.FindByID[models.BacktestRunsModelType](t, models.BacktestRunsModel, idRunObject)
		if run.IDTrigger != trigger.ID || run.IDDataset != dataset.ID || run.DatasetSha256 != "sha-actual" || run.TagStatus != cmm.BacktestRunStatusQueued.Tag {
			t.Errorf("corrida = trigger %s dataset %s sha %s status %s", run.IDTrigger.Hex(), run.IDDataset.Hex(), run.DatasetSha256, run.TagStatus)
		}
		if run.Settings != models.AgentBacktestSettings() || run.IDUser != owner.IDUser {
			t.Errorf("settings = %+v y dueño = %s, se esperaban los del agente", run.Settings, run.IDUser.Hex())
		}
	})

	t.Run("sin dataset no encola", func(t *testing.T) {
		testutil.RequireMongo(t)
		_, trigger := agentBacktestFixture()

		idRun, err := services.QueueAgentTriggerBacktestService(trigger, owner)
		testutil.RequireEmptyError(t, err)
		if idRun != "" || testutil.CountDocuments(t, models.BacktestRunsModel, bson.M{}) != 0 {
			t.Errorf("idRun = %q, no se esperaba corrida", idRun)
		}
	})

	t.Run("sin pine_code no encola", func(t *testing.T) {
		testutil.RequireMongo(t)
		dataset, trigger := agentBacktestFixture()
		trigger.PineCode = nil
		testutil.InsertDocuments(t, models.BacktestDatasetsModel, dataset)

		idRun, err := services.QueueAgentTriggerBacktestService(trigger, owner)
		testutil.RequireEmptyError(t, err)
		if idRun != "" || testutil.CountDocuments(t, models.BacktestRunsModel, bson.M{}) != 0 {
			t.Errorf("idRun = %q, no se esperaba corrida", idRun)
		}
	})
}

func TestQueuePendingAgentBacktestsService_Mongo(t *testing.T) {
	owner := models.RecordOwnerData{IDUser: primitive.NewObjectID(), TagTypePrivilege: cmm.UserPrivilegeSuperUser.Tag}

	t.Run("encola solo los triggers sin corrida que sirva", func(t *testing.T) {
		testutil.RequireMongo(t)
		dataset, awaiting := agentBacktestFixture()

		// Mismo asset y temporalidad pero con una corrida que sirve o en otro status
		queued, successSameFile, successOldFile, failed, approved, otherTimeframe := awaiting, awaiting, awaiting, awaiting, awaiting, awaiting
		for i, trigger := range []*models.TriggersModelType{&queued, &successSameFile, &successOldFile, &failed, &approved, &otherTimeframe} {
			trigger.ID = primitive.NewObjectID()
			trigger.Tag = fmt.Sprintf("BTC-AGENTE-%d", i)
		}
		approved.TagStatus = cmm.GenericStatusPendingForApprove.Tag
		otherTimeframe.IDCandlestickTimeframe = primitive.NewObjectID()

		testutil.InsertDocuments(t, models.BacktestDatasetsModel, dataset)
		testutil.InsertDocuments(t, models.TriggersModel, awaiting, queued, successSameFile, successOldFile, failed, approved, otherTimeframe)
		testutil.InsertDocuments(t, models.BacktestRunsModel,
			backtestRunOf(queued, cmm.BacktestRunStatusQueued, "sha-viejo"),
			backtestRunOf(successSameFile, cmm.BacktestRunStatusSuccess, "sha-actual"),
			backtestRunOf(successOldFile, cmm.BacktestRunStatusSuccess, "sha-viejo"),
			backtestRunOf(failed, cmm.BacktestRunStatusFailed, "sha-actual"),
		)

		idRuns, err := services.QueuePendingAgentBacktestsService(dataset.ID, owner)
		testutil.RequireEmptyError(t, err)

		// El que espera, el de una corrida exitosa sobre otro archivo y el de una corrida fallida
		want := map[primitive.ObjectID]bool{awaiting.ID: true, successOldFile.ID: true, failed.ID: true}
		if len(idRuns) != len(want) {
			t.Fatalf("corridas encoladas = %d, se esperaban %d", len(idRuns), len(want))
		}
		for _, idRun := range idRuns {
			idRunObject, errParse := cmm.ParseHexToObjectId(idRun)
			testutil.RequireEmptyError(t, errParse)
			run := testutil.FindByID[models.BacktestRunsModelType](t, models.BacktestRunsModel, idRunObject)
			if !want[run.IDTrigger] || run.DatasetSha256 != "sha-actual" || run.TagStatus != cmm.BacktestRunStatusQueued.Tag {
				t.Errorf("corrida inesperada: trigger %s sha %s status %s", run.TagTrigger, run.DatasetSha256, run.TagStatus)
			}
		}
	})

	t.Run("sin triggers esperando no encola", func(t *testing.T) {
		testutil.RequireMongo(t)
		dataset, _ := agentBacktestFixture()
		testutil.InsertDocuments(t, models.BacktestDatasetsModel, dataset)

		idRuns, err := services.QueuePendingAgentBacktestsService(dataset.ID, owner)
		testutil.RequireEmptyError(t, err)
		if len(idRuns) != 0 {
			t.Errorf("corridas = %v, no se esperaba ninguna", idRuns)
		}
	})

	t.Run("dataset inexistente", func(t *testing.T) {
		testutil.RequireMongo(t)

		_, err := services.QueuePendingAgentBacktestsService(primitive.NewObjectID(), owner)
		testutil.RequireTrackingCode(t, err, "SOPRE150")
	})
}

func TestJudgeAgentTriggerService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 29, 21, 0, 0, 0, time.UTC)
	step := models.AgentRunStep{Agent: "FINANCIAL_JUDGE", Attempt: 1, Output: map[string]any{"decision": "x"}, Problems: []string{}, CreatedAt: now}

	// setup trigger que espera al agente financiero con la corrida que lo creo
	setup := func(t *testing.T, status cmm.CatalogStatus) (primitive.ObjectID, models.AgentRunsModelType) {
		t.Helper()
		testutil.RequireMongo(t)
		idTrigger := primitive.NewObjectID()
		testutil.InsertDocuments(t, models.TriggersModel, mongoTrigger(idTrigger, "BTC-AGENTE", status, nil, false))
		existing := primitive.NewObjectID()
		run := models.AgentRunsModelType{
			ID: primitive.NewObjectID(), IDTrigger: &idTrigger, IDConditions: []primitive.ObjectID{existing},
			Steps: []models.AgentRunStep{{Agent: "TRIGGER_COMPOSER", Attempt: 1, Output: map[string]any{}, Problems: []string{}}}, Reviews: []models.AgentRunReview{},
		}
		testutil.InsertDocuments(t, models.AgentRunsModel, run)
		return idTrigger, run
	}

	t.Run("aprobado pasa a la revision del super usuario", func(t *testing.T) {
		idTrigger, run := setup(t, cmm.GenericStatusPendingFinancialAgent)

		err := services.JudgeAgentTriggerService(services.AgentTriggerJudgement{IDRun: run.ID, IDTrigger: idTrigger, Decision: cmm.AgentJudgeDecisionApproved, Steps: []models.AgentRunStep{step}}, now)
		testutil.RequireEmptyError(t, err)

		requireTriggerStatus(t, idTrigger, cmm.GenericStatusPendingForApprove, false)
		saved := testutil.FindByID[models.AgentRunsModelType](t, models.AgentRunsModel, run.ID)
		if len(saved.Steps) != 2 || saved.Steps[1].Agent != "FINANCIAL_JUDGE" || len(saved.Reviews) != 0 || *saved.IDTrigger != idTrigger {
			t.Errorf("corrida = pasos %d, revisiones %d, trigger %s", len(saved.Steps), len(saved.Reviews), saved.IDTrigger.Hex())
		}
	})

	t.Run("rechazado queda no aprobado con la revision", func(t *testing.T) {
		idTrigger, run := setup(t, cmm.GenericStatusPendingFinancialAgent)
		review := models.AgentRunReview{Entity: "TRIGGER", IDEntity: idTrigger, Decision: "REJECT", Comment: "Financial Judge (REJECTED): sin edge", ReviewedAt: now}

		err := services.JudgeAgentTriggerService(services.AgentTriggerJudgement{IDRun: run.ID, IDTrigger: idTrigger, Decision: cmm.AgentJudgeDecisionRejected, Steps: []models.AgentRunStep{step}, Review: &review}, now)
		testutil.RequireEmptyError(t, err)

		requireTriggerStatus(t, idTrigger, cmm.GenericStatusNotApproved, false)
		requireRunReviews(t, run.ID, idTrigger)
	})

	t.Run("cambios pedidos apuntan la corrida al trigger corregido", func(t *testing.T) {
		idTrigger, run := setup(t, cmm.GenericStatusPendingFinancialAgent)
		idNewTrigger := primitive.NewObjectID()
		newCondition := primitive.NewObjectID()
		review := models.AgentRunReview{Entity: "TRIGGER", IDEntity: idTrigger, Decision: "REJECT", Comment: "Financial Judge (CHANGES_REQUESTED): stop", ReviewedAt: now}
		rework := models.AgentRunStep{Agent: "PINE_AUTHOR", Attempt: 2, Output: map[string]any{}, Problems: []string{}, CreatedAt: now}

		err := services.JudgeAgentTriggerService(services.AgentTriggerJudgement{
			IDRun: run.ID, IDTrigger: idTrigger, Decision: cmm.AgentJudgeDecisionChangesRequested, Steps: []models.AgentRunStep{step, rework},
			Review: &review, IDNewTrigger: &idNewTrigger, IDConditions: []primitive.ObjectID{newCondition, run.IDConditions[0]},
		}, now)
		testutil.RequireEmptyError(t, err)

		requireTriggerStatus(t, idTrigger, cmm.GenericStatusNotApproved, false)
		saved := testutil.FindByID[models.AgentRunsModelType](t, models.AgentRunsModel, run.ID)
		if saved.IDTrigger == nil || *saved.IDTrigger != idNewTrigger {
			t.Errorf("id_trigger = %v, se esperaba el trigger corregido", saved.IDTrigger)
		}
		if len(saved.Steps) != 3 || len(saved.Reviews) != 1 {
			t.Errorf("pasos = %d y revisiones = %d, se esperaban 3 y 1", len(saved.Steps), len(saved.Reviews))
		}
		// Sin duplicar la condicion que ya estaba
		if len(saved.IDConditions) != 2 || !slices.Contains(saved.IDConditions, newCondition) {
			t.Errorf("condiciones = %v", saved.IDConditions)
		}
	})

	t.Run("revisado antes por el super usuario", func(t *testing.T) {
		idTrigger, run := setup(t, cmm.GenericStatusActive)

		err := services.JudgeAgentTriggerService(services.AgentTriggerJudgement{IDRun: run.ID, IDTrigger: idTrigger, Decision: cmm.AgentJudgeDecisionApproved, Steps: []models.AgentRunStep{step}}, now)
		testutil.RequireTrackingCode(t, err, "SOPRE153")
		requireTriggerStatus(t, idTrigger, cmm.GenericStatusActive, false)
		if saved := testutil.FindByID[models.AgentRunsModelType](t, models.AgentRunsModel, run.ID); len(saved.Steps) != 1 {
			t.Errorf("pasos = %d, la corrida no debia cambiar", len(saved.Steps))
		}
	})

	t.Run("la corrida ya no apunta al trigger hace rollback", func(t *testing.T) {
		idTrigger, _ := setup(t, cmm.GenericStatusPendingFinancialAgent)

		err := services.JudgeAgentTriggerService(services.AgentTriggerJudgement{IDRun: primitive.NewObjectID(), IDTrigger: idTrigger, Decision: cmm.AgentJudgeDecisionApproved, Steps: []models.AgentRunStep{step}}, now)
		testutil.RequireTrackingCode(t, err, "SOPRE155")
		requireTriggerStatus(t, idTrigger, cmm.GenericStatusPendingFinancialAgent, false)
	})
}

func TestJudgeQueueServices_Mongo(t *testing.T) {
	t.Run("triggers que esperan al agente financiero, los mas antiguos primero", func(t *testing.T) {
		testutil.RequireMongo(t)
		older, newer, approved, deleted := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
		documents := []any{}
		for _, doc := range []struct {
			id      primitive.ObjectID
			status  cmm.CatalogStatus
			deleted bool
			day     int
		}{{newer, cmm.GenericStatusPendingFinancialAgent, false, 3}, {older, cmm.GenericStatusPendingFinancialAgent, false, 1}, {approved, cmm.GenericStatusPendingForApprove, false, 2}, {deleted, cmm.GenericStatusPendingFinancialAgent, true, 0}} {
			trigger := mongoTrigger(doc.id, "T-"+doc.id.Hex(), doc.status, nil, doc.deleted)
			trigger["created_date"] = time.Date(2026, 12, doc.day+1, 0, 0, 0, 0, time.UTC)
			documents = append(documents, trigger)
		}
		testutil.InsertDocuments(t, models.TriggersModel, documents...)

		triggers, err := services.GetPendingFinancialAgentTriggersService(10)
		testutil.RequireEmptyError(t, err)
		if len(triggers) != 2 || triggers[0].ID != older || triggers[1].ID != newer {
			t.Errorf("triggers = %v, se esperaban el mas antiguo y el nuevo", triggers)
		}

		limited, err := services.GetPendingFinancialAgentTriggersService(1)
		testutil.RequireEmptyError(t, err)
		if len(limited) != 1 || limited[0].ID != older {
			t.Errorf("con limite 1 = %v", limited)
		}
	})

	t.Run("corrida y ultimo backtest del trigger", func(t *testing.T) {
		testutil.RequireMongo(t)
		idTrigger := primitive.NewObjectID()
		run := models.AgentRunsModelType{ID: primitive.NewObjectID(), IDTrigger: &idTrigger, Steps: []models.AgentRunStep{}, Reviews: []models.AgentRunReview{}}
		testutil.InsertDocuments(t, models.AgentRunsModel, run)
		trigger := models.TriggersModelType{ID: idTrigger}
		oldRun := backtestRunOf(trigger, cmm.BacktestRunStatusFailed, "a")
		oldRun.CreatedDate = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		latest := backtestRunOf(trigger, cmm.BacktestRunStatusSuccess, "b")
		latest.CreatedDate = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
		latest.Trades = []models.BacktestTrade{{Variant: cmm.BacktestVariantTriggerOnly, ExitReason: cmm.BacktestExitTakeProfit}}
		testutil.InsertDocuments(t, models.BacktestRunsModel, latest, oldRun)

		gotRun, err := services.GetAgentRunByTriggerService(idTrigger)
		testutil.RequireEmptyError(t, err)
		if gotRun.ID != run.ID {
			t.Errorf("corrida = %s, se esperaba %s", gotRun.ID.Hex(), run.ID.Hex())
		}
		gotBacktest, err := services.GetLatestBacktestRunByTriggerService(idTrigger)
		testutil.RequireEmptyError(t, err)
		if gotBacktest.ID != latest.ID || len(gotBacktest.Trades) != 1 {
			t.Errorf("backtest = %s con %d operaciones, se esperaba el ultimo con sus operaciones", gotBacktest.ID.Hex(), len(gotBacktest.Trades))
		}

		missingRun, err := services.GetAgentRunByTriggerService(primitive.NewObjectID())
		testutil.RequireEmptyError(t, err)
		missingBacktest, err := services.GetLatestBacktestRunByTriggerService(primitive.NewObjectID())
		testutil.RequireEmptyError(t, err)
		if !missingRun.ID.IsZero() || !missingBacktest.ID.IsZero() {
			t.Error("se esperaban vacios para un trigger sin corrida ni backtest")
		}
	})
}

// runRequest corrida a demanda del flujo con el status, la fecha de creacion y el inicio enviados
func runRequest(flow cmm.CatalogStatus, status cmm.CatalogStatus, createdDate time.Time, startedAt *time.Time) models.AgentRunRequestsModelType {
	return models.AgentRunRequestsModelType{
		ID:          primitive.NewObjectID(),
		IDFlow:      flow.ID,
		TagFlow:     flow.Tag,
		IDStatus:    status.ID,
		TagStatus:   status.Tag,
		StartedAt:   startedAt,
		CreatedDate: createdDate,
	}
}

// pendingInstruction instruccion pendiente creada en createdDate
func pendingInstruction(createdDate time.Time) models.AgentInstructionsModelType {
	return models.AgentInstructionsModelType{
		ID:          primitive.NewObjectID(),
		Instruction: "Revisar el oro como cobertura",
		IDStatus:    cmm.AgentInstructionStatusPending.ID,
		TagStatus:   cmm.AgentInstructionStatusPending.Tag,
		CreatedDate: createdDate,
	}
}

func TestClaimAgentRunRequestService_Mongo(t *testing.T) {
	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)

	t.Run("sin pendientes no toma nada", func(t *testing.T) {
		testutil.RequireMongo(t)
		testutil.InsertDocuments(t, models.AgentRunRequestsModel,
			runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusDone, now.Add(-time.Hour), nil),
		)

		_, found, err := services.ClaimAgentRunRequestService(now)
		testutil.RequireEmptyError(t, err)
		if found {
			t.Fatal("se tomo una corrida sin haber pendientes")
		}
	})

	t.Run("toma la pendiente mas antigua y no las borradas", func(t *testing.T) {
		testutil.RequireMongo(t)
		deleted := runRequest(cmm.AgentRequestFlowAgents, cmm.AgentRequestStatusPending, now.Add(-3*time.Hour), nil)
		deleted.LogicalDelete = true
		oldest := runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusPending, now.Add(-2*time.Hour), nil)
		newest := runRequest(cmm.AgentRequestFlowAgents, cmm.AgentRequestStatusPending, now.Add(-time.Hour), nil)
		testutil.InsertDocuments(t, models.AgentRunRequestsModel, newest, deleted, oldest)

		claimed, found, err := services.ClaimAgentRunRequestService(now)
		testutil.RequireEmptyError(t, err)
		if !found || claimed.ID != oldest.ID {
			t.Fatalf("tomada = %s (found %v), se esperaba %s", claimed.ID.Hex(), found, oldest.ID.Hex())
		}
		if claimed.TagStatus != cmm.AgentRequestStatusRunning.Tag || claimed.StartedAt == nil || !claimed.StartedAt.Equal(now) {
			t.Errorf("status = %s y started_at = %v, se esperaban %s y %v", claimed.TagStatus, claimed.StartedAt, cmm.AgentRequestStatusRunning.Tag, now)
		}
		if got := testutil.FindByID[models.AgentRunRequestsModelType](t, models.AgentRunRequestsModel, newest.ID); got.TagStatus != cmm.AgentRequestStatusPending.Tag {
			t.Errorf("la mas reciente quedo en %s, se esperaba pendiente", got.TagStatus)
		}
	})

	t.Run("da por fallidas las vencidas sin repetirlas", func(t *testing.T) {
		testutil.RequireMongo(t)
		staleStart := now.Add(-cmm.AgentRunRequestTimeout - time.Minute)
		recentStart := now.Add(-time.Hour)
		stale := runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusRunning, now.AddDate(0, 0, -1), &staleStart)
		recent := runRequest(cmm.AgentRequestFlowAgents, cmm.AgentRequestStatusRunning, now.Add(-2*time.Hour), &recentStart)
		testutil.InsertDocuments(t, models.AgentRunRequestsModel, stale, recent)

		_, found, err := services.ClaimAgentRunRequestService(now)
		testutil.RequireEmptyError(t, err)
		if found {
			t.Fatal("se tomo una corrida en ejecucion")
		}
		got := testutil.FindByID[models.AgentRunRequestsModelType](t, models.AgentRunRequestsModel, stale.ID)
		if got.TagStatus != cmm.AgentRequestStatusFailed.Tag || got.Error == nil || got.FinishedAt == nil {
			t.Errorf("vencida = %s, error %v, finished_at %v; se esperaba fallida con motivo", got.TagStatus, got.Error, got.FinishedAt)
		}
		if got := testutil.FindByID[models.AgentRunRequestsModelType](t, models.AgentRunRequestsModel, recent.ID); got.TagStatus != cmm.AgentRequestStatusRunning.Tag {
			t.Errorf("la reciente quedo en %s, se esperaba en ejecucion", got.TagStatus)
		}
	})
}

func TestFinishAgentRunRequestService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	started := now.Add(-time.Hour)
	running := runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusRunning, now.Add(-2*time.Hour), &started)
	pending := runRequest(cmm.AgentRequestFlowAgents, cmm.AgentRequestStatusPending, now.Add(-2*time.Hour), nil)
	testutil.InsertDocuments(t, models.AgentRunRequestsModel, running, pending)

	message := "La empresa de agentes fallo"
	err := services.FinishAgentRunRequestService(running.ID, cmm.AgentRequestStatusFailed, &message, now)
	testutil.RequireEmptyError(t, err)
	got := testutil.FindByID[models.AgentRunRequestsModelType](t, models.AgentRunRequestsModel, running.ID)
	if got.TagStatus != cmm.AgentRequestStatusFailed.Tag || got.Error == nil || *got.Error != message || got.FinishedAt == nil || !got.FinishedAt.Equal(now) {
		t.Errorf("corrida = %+v, se esperaba fallida con el motivo y finished_at", got)
	}

	// Ya cerrada o nunca tomada: no se toca
	err = services.FinishAgentRunRequestService(running.ID, cmm.AgentRequestStatusDone, nil, now)
	testutil.RequireTrackingCode(t, err, "SOPRE171")
	err = services.FinishAgentRunRequestService(pending.ID, cmm.AgentRequestStatusDone, nil, now)
	testutil.RequireTrackingCode(t, err, "SOPRE171")
}

func TestCreateAgentRunRequestService_Mongo(t *testing.T) {
	owner := models.RecordOwnerData{IDUser: primitive.NewObjectID(), TagTypePrivilege: cmm.UserPrivilegeSuperUser.Tag}

	t.Run("con instruccion guarda ambas", func(t *testing.T) {
		testutil.RequireMongo(t)
		instruction, err := models.NewAgentInstructionModel("Estudiar el oro como cobertura", owner)
		testutil.RequireEmptyError(t, err)
		request, err := models.NewAgentRunRequestModel(cmm.AgentRequestFlowCompany, &instruction.ID, owner)
		testutil.RequireEmptyError(t, err)

		idRequest, err := services.CreateAgentRunRequestService(request, &instruction)
		testutil.RequireEmptyError(t, err)
		if idRequest != request.ID.Hex() {
			t.Errorf("id = %s, se esperaba %s", idRequest, request.ID.Hex())
		}
		saved := testutil.FindByID[models.AgentRunRequestsModelType](t, models.AgentRunRequestsModel, request.ID)
		if saved.IDInstruction == nil || *saved.IDInstruction != instruction.ID {
			t.Errorf("id_instruction = %v, se esperaba %s", saved.IDInstruction, instruction.ID.Hex())
		}
		if got := testutil.FindByID[models.AgentInstructionsModelType](t, models.AgentInstructionsModel, instruction.ID); got.TagStatus != cmm.AgentInstructionStatusPending.Tag {
			t.Errorf("instruccion = %s, se esperaba pendiente", got.TagStatus)
		}
	})

	t.Run("si el pedido falla no queda la instruccion", func(t *testing.T) {
		testutil.RequireMongo(t)
		existing := runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusDone, time.Now().UTC(), nil)
		testutil.InsertDocuments(t, models.AgentRunRequestsModel, existing)

		instruction, err := models.NewAgentInstructionModel("Estudiar el oro como cobertura", owner)
		testutil.RequireEmptyError(t, err)
		// Mismo _id que una corrida existente: el segundo insert falla y la transaccion se deshace
		request := existing
		request.IDInstruction = &instruction.ID

		_, err = services.CreateAgentRunRequestService(request, &instruction)
		testutil.RequireTrackingCode(t, err, "SOPRE164")
		if n := testutil.CountDocuments(t, models.AgentInstructionsModel, bson.M{"_id": instruction.ID}); n != 0 {
			t.Errorf("instrucciones = %d, se esperaba 0 (rollback)", n)
		}
	})
}

func TestDeleteAgentRunRequestService_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	started := now.Add(-time.Hour)
	pending := runRequest(cmm.AgentRequestFlowCompany, cmm.AgentRequestStatusPending, now.Add(-time.Hour), nil)
	running := runRequest(cmm.AgentRequestFlowAgents, cmm.AgentRequestStatusRunning, now.Add(-time.Hour), &started)
	testutil.InsertDocuments(t, models.AgentRunRequestsModel, pending, running)

	testutil.RequireEmptyError(t, services.DeleteAgentRunRequestService(pending.ID, now))
	if got := testutil.FindByID[models.AgentRunRequestsModelType](t, models.AgentRunRequestsModel, pending.ID); !got.LogicalDelete {
		t.Error("la pendiente no quedo borrada")
	}
	testutil.RequireTrackingCode(t, services.DeleteAgentRunRequestService(running.ID, now), "SOPRE167")
}

func TestAgentInstructionServices_Mongo(t *testing.T) {
	testutil.RequireMongo(t)
	now := time.Date(2026, 12, 29, 15, 0, 0, 0, time.UTC)
	first := pendingInstruction(now.Add(-2 * time.Hour))
	second := pendingInstruction(now.Add(-time.Hour))
	deleted := pendingInstruction(now.Add(-3 * time.Hour))
	deleted.LogicalDelete = true
	testutil.InsertDocuments(t, models.AgentInstructionsModel, second, first, deleted)

	count, err := services.CountPendingAgentInstructionsService()
	testutil.RequireEmptyError(t, err)
	if count != 2 {
		t.Errorf("pendientes = %d, se esperaban 2", count)
	}
	pending, err := services.GetPendingAgentInstructionsService()
	testutil.RequireEmptyError(t, err)
	if len(pending) != 2 || pending[0].ID != first.ID || pending[1].ID != second.ID {
		t.Fatalf("pendientes = %v, se esperaban la mas antigua primero", pending)
	}

	// Solo se consumen las que siguen pendientes
	idCompanyRun := primitive.NewObjectID()
	testutil.RequireEmptyError(t, services.ConsumeAgentInstructionsService([]primitive.ObjectID{first.ID, deleted.ID}, idCompanyRun, now))
	got := testutil.FindByID[models.AgentInstructionsModelType](t, models.AgentInstructionsModel, first.ID)
	if got.TagStatus != cmm.AgentInstructionStatusConsumed.Tag || got.IDCompanyRun == nil || *got.IDCompanyRun != idCompanyRun || got.ConsumedAt == nil {
		t.Errorf("consumida = %+v, se esperaba leida por la corrida %s", got, idCompanyRun.Hex())
	}
	if got := testutil.FindByID[models.AgentInstructionsModelType](t, models.AgentInstructionsModel, deleted.ID); got.TagStatus != cmm.AgentInstructionStatusPending.Tag {
		t.Errorf("la borrada quedo en %s", got.TagStatus)
	}

	// Una consumida ya no se puede borrar; la pendiente si
	testutil.RequireTrackingCode(t, services.DeleteAgentInstructionService(first.ID, now), "SOPRE160")
	testutil.RequireEmptyError(t, services.DeleteAgentInstructionService(second.ID, now))
	count, err = services.CountPendingAgentInstructionsService()
	testutil.RequireEmptyError(t, err)
	if count != 0 {
		t.Errorf("pendientes = %d, se esperaban 0", count)
	}
}
