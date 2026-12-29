package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	cmm "c_trd/common"
	"c_trd/models"
	"c_trd/providers"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/writeconcern"
)

// CreateOpportunityService inserts a new document into the opportunities collection
func CreateOpportunityService(opportunity models.OpportunitiesModelType) (string, *cmm.ErrorHandler) {
	// 1. Set default metadata values for the new document
	if opportunity.ID == primitive.NilObjectID {
		opportunity.ID = primitive.NewObjectID()
	}

	// 2. Set timeout context for the query //TODO: crear un ctx generico para las operaciones de bd
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 3. Execute query
	result, err := models.OpportunitiesModel.InsertOne(ctx, opportunity)
	if err != nil {
		// El indice unico uniq_opp_trigger_open rechazo el insert: ya hay una oportunidad en curso o activa del trigger
		if mongo.IsDuplicateKeyError(err) {
			return "", cmm.NewErrorHandler(err, "Ya existe una oportunidad en curso o activa para este trigger.", cmm.LevelError, "SOPRE021")
		}

		return "", cmm.NewErrorHandler(err, err.Error(), cmm.LevelDatabase, "SOPRE001")
	}

	// 4. Extract and parse the inserted ID
	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE002")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// UpdateOpportunitiesStatus actualiza las oportunidades
func UpdateOpportunitiesStatus(ctx context.Context, idCondition primitive.ObjectID, newIDStatus primitive.ObjectID, newTagStatus string, newStatus string,
) *cmm.ErrorHandler {
	// filter
	filter := bson.M{"conditions.id_condition": idCondition}
	// Update
	update := bson.M{
		"$set": bson.M{
			"conditions.$.id_status":  newIDStatus,
			"conditions.$.tag_status": newTagStatus,
			"conditions.$.status":     newStatus,
			"last_updated_at":         time.Now().UTC(), // Actualiza la fecha a nivel raíz del documento
		},
	}

	// Usa el ctx (que será el SessionContext durante la transacción)
	result, err := models.OpportunitiesModel.UpdateMany(ctx, filter, update)
	// Check error
	if err != nil {
		return cmm.NewErrorHandler(err, "Error actualizando las oportunidades.", cmm.LevelDatabase, "SOPRE003")
	}
	// Chequeamos que algo se haya actualizado
	if result.ModifiedCount < 1 {
		return cmm.NewErrorHandler(err, "Ningun registro actualizado.", cmm.LevelDatabase, "SOPRE004")
	}

	return cmm.NewEmptyErrorHandler()
}

// ExpireOpportunitiesService cambia a EXPIRED las oportunidades en curso cuya fecha de expiracion ya paso.
// Cada documento se actualiza de forma atomica, asi no se pisa una oportunidad que cambio de status
func ExpireOpportunitiesService(now time.Time) (int64, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{
		"tag_status":      cmm.OpportunityStatusOngoing.Tag,
		"logical_delete":  false,
		"expiration_date": bson.M{"$lte": now},
	}
	update := bson.M{
		"$set": bson.M{
			"id_status":       cmm.OpportunityStatusExpired.ID,
			"tag_status":      cmm.OpportunityStatusExpired.Tag,
			"status":          cmm.OpportunityStatusExpired.Name,
			"last_updated_at": now,
		},
	}

	result, err := models.OpportunitiesModel.UpdateMany(ctx, filter, update)
	if err != nil {
		return 0, cmm.NewErrorHandler(err, "Error expirando las oportunidades.", cmm.LevelDatabase, "SOPRE020")
	}

	return result.ModifiedCount, cmm.NewEmptyErrorHandler()
}

// CancelOpportunityService cambia a CANCELED una oportunidad en curso o activa y guarda la razon de cancelacion y el
// precio en price_achieved. El filtro vuelve a validar el status, asi no se cancela una que cambio desde que se consulto
func CancelOpportunityService(idOpportunity primitive.ObjectID, cancelReason models.CatalogsModelType, priceAchieved float64, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{
		"_id": idOpportunity,
		"tag_status": bson.M{"$in": []string{
			cmm.OpportunityStatusOngoing.Tag,
			cmm.OpportunityStatusActive.Tag,
		}},
		"logical_delete": false,
	}
	update := bson.M{
		"$set": bson.M{
			"id_status":         cmm.OpportunityStatusCanceled.ID,
			"tag_status":        cmm.OpportunityStatusCanceled.Tag,
			"status":            cmm.OpportunityStatusCanceled.Name,
			"price_achieved":    priceAchieved,
			"id_cancel":         cancelReason.ID,
			"tag_cancel_reason": cancelReason.Tag,
			"cancel_reason":     cancelReason.Name,
			"last_updated_at":   now,
		},
	}

	result, err := models.OpportunitiesModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error cancelando la oportunidad.", cmm.LevelDatabase, "SOPRE048")
	}

	if result.MatchedCount < 1 {
		return cmm.NewErrorHandler(fmt.Errorf("opportunity %s", idOpportunity.Hex()), "La oportunidad ya no esta en curso ni activa.", cmm.LevelError, "SOPRE049")
	}

	return cmm.NewEmptyErrorHandler()
}

// finishedOpportunitiesFilter oportunidades activas cuya fecha de expiracion ya paso
func finishedOpportunitiesFilter(now time.Time) bson.M {
	return bson.M{
		"tag_status":      cmm.OpportunityStatusActive.Tag,
		"logical_delete":  false,
		"expiration_date": bson.M{"$lte": now},
	}
}

// OpportunityFinish oportunidad que pasa a FINISHED con el precio de mercado de su asset (nil si no se obtuvo)
type OpportunityFinish struct {
	IDOpportunity primitive.ObjectID
	PriceAchieved *float64
}

// FinishOpportunitiesService cambia a FINISHED las oportunidades y guarda su precio en price_achieved. Cada oportunidad
// se vuelve a filtrar con finishedOpportunitiesFilter, asi no se finaliza una que cambio desde que se listo
func FinishOpportunitiesService(finishes []OpportunityFinish, now time.Time) (int64, *cmm.ErrorHandler) {
	if len(finishes) == 0 {
		return 0, cmm.NewEmptyErrorHandler()
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	writes := make([]mongo.WriteModel, 0, len(finishes))
	for _, finish := range finishes {
		filter := finishedOpportunitiesFilter(now)
		filter["_id"] = finish.IDOpportunity

		update := bson.M{
			"$set": bson.M{
				"id_status":       cmm.OpportunityStatusFinished.ID,
				"tag_status":      cmm.OpportunityStatusFinished.Tag,
				"status":          cmm.OpportunityStatusFinished.Name,
				"price_achieved":  finish.PriceAchieved,
				"last_updated_at": now,
			},
		}

		writes = append(writes, mongo.NewUpdateOneModel().SetFilter(filter).SetUpdate(update))
	}

	result, err := models.OpportunitiesModel.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false))
	if err != nil {
		return 0, cmm.NewErrorHandler(err, "Error finalizando las oportunidades.", cmm.LevelDatabase, "SOPRE050")
	}

	return result.ModifiedCount, cmm.NewEmptyErrorHandler()
}

// UpdateCondition actualiza la condición
func UpdateCondition(ctx context.Context, idCondition primitive.ObjectID, newIDStatus primitive.ObjectID, newTagStatus string, newStatus string) *cmm.ErrorHandler {
	filter := bson.M{"_id": idCondition}

	// Update
	update := bson.M{
		"$set": bson.M{
			"status":          newStatus,
			"last_updated_at": time.Now().UTC(),
		},
	}

	// Usa el ctx
	_, err := models.ConditionsModel.UpdateOne(ctx, filter, update)
	// Check error
	if err != nil {
		return cmm.NewErrorHandler(err, "Error actualizando las oportunidades.", cmm.LevelDatabase, "SOPRE005")
	}

	return cmm.NewEmptyErrorHandler()
}

// --- CSV de Google Trends por asset ---

// Formatos de fecha de la primera columna del CSV de Google Trends (por hora, por dia/semana y por mes)
var googleTrendsDateLayouts = []string{"2006-01-02T15", "2006-01-02", "2006-01"}

// ParseGoogleTrendsCSVService convierte el CSV exportado de Google Trends en una serie.
// Se ignoran las lineas previas a los datos (categoria y encabezado). Si el ultimo periodo no
// habia terminado en uploadedAt se descarta porque Google lo muestra incompleto
func ParseGoogleTrendsCSVService(content []byte, uploadedAt time.Time) (providers.GoogleTrendsFileSeries, *cmm.ErrorHandler) {
	series := providers.GoogleTrendsFileSeries{UploadedAt: uploadedAt.UTC()}

	reader := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))))
	reader.FieldsPerRecord = -1
	reader.LazyQuotes = true

	records, err := reader.ReadAll()
	if err != nil {
		return series, cmm.NewErrorHandler(err, "El archivo no es un CSV valido", cmm.LevelError, "SOPRE006")
	}

	var header []string
	for _, record := range records {
		date, isDate := parseGoogleTrendsDate(record[0])
		if !isDate {
			// Las filas antes de los datos son la categoria y el encabezado, despues de los datos no se esperan mas filas
			if len(series.Points) > 0 {
				return series, cmm.NewErrorHandler(fmt.Errorf("row %q", strings.Join(record, ",")), "El CSV tiene filas invalidas despues de los datos", cmm.LevelError, "SOPRE007")
			}
			header = record
			continue
		}

		// Solo se acepta una busqueda por archivo, una comparacion de varias no tiene un unico valor por fecha
		if len(record) != 2 {
			return series, cmm.NewErrorHandler(fmt.Errorf("got %d columns", len(record)), "El CSV debe tener una sola busqueda (fecha y valor)", cmm.LevelError, "SOPRE008")
		}

		value, err := parseGoogleTrendsCSVValue(record[1])
		if !err.IsEmtpy() {
			return series, err
		}

		if len(series.Points) > 0 && !date.After(series.Points[len(series.Points)-1].Date) {
			return series, cmm.NewErrorHandler(fmt.Errorf("date %s", record[0]), "Las fechas del CSV deben estar en orden ascendente", cmm.LevelError, "SOPRE009")
		}

		series.Points = append(series.Points, providers.GoogleTrendsFilePoint{Date: date, Value: value})
	}

	if len(series.Points) < 2 {
		return series, cmm.NewErrorHandler(fmt.Errorf("got %d points", len(series.Points)), "El CSV debe tener al menos 2 fechas", cmm.LevelError, "SOPRE010")
	}

	// El encabezado de la busqueda tiene el formato "<keyword>: (<region>)"
	if len(header) == 2 {
		keyword, _, _ := strings.Cut(header[1], ": (")
		series.Keyword = strings.TrimSpace(keyword)
	}

	// El periodo se calcula con las dos ultimas fechas y se descarta el ultimo punto si no habia terminado
	last := series.Points[len(series.Points)-1].Date
	period := last.Sub(series.Points[len(series.Points)-2].Date)
	series.PeriodSeconds = int64(period / time.Second)
	if last.Add(period).After(series.UploadedAt) {
		series.Points = series.Points[:len(series.Points)-1]
	}

	if len(series.Points) < 2 {
		return series, cmm.NewErrorHandler(fmt.Errorf("got %d complete points", len(series.Points)), "El CSV debe tener al menos 2 periodos completos", cmm.LevelError, "SOPRE011")
	}

	return series, cmm.NewEmptyErrorHandler()
}

// SaveGoogleTrendsFileService guarda el CSV del asset reemplazando el anterior. Se escribe en un archivo
// temporal y se renombra para que una lectura concurrente nunca vea un archivo a medias
func SaveGoogleTrendsFileService(idAsset primitive.ObjectID, content []byte) *cmm.ErrorHandler {
	dir := googleTrendsDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return cmm.NewErrorHandler(err, "Error creando la carpeta de Google Trends", cmm.LevelFatal, "SOPRE012")
	}

	tmp, err := os.CreateTemp(dir, idAsset.Hex()+"-*.tmp")
	if err != nil {
		return cmm.NewErrorHandler(err, "Error creando el archivo temporal", cmm.LevelFatal, "SOPRE013")
	}
	defer os.Remove(tmp.Name())

	_, writeErr := tmp.Write(content)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return cmm.NewErrorHandler(err, "Error escribiendo el archivo temporal", cmm.LevelFatal, "SOPRE014")
	}

	if err := os.Rename(tmp.Name(), googleTrendsFilePath(idAsset)); err != nil {
		return cmm.NewErrorHandler(err, "Error reemplazando el CSV del asset", cmm.LevelFatal, "SOPRE015")
	}

	return cmm.NewEmptyErrorHandler()
}

// GetGoogleTrendsFileService lee y parsea el CSV del asset. La fecha de subida es la fecha de modificacion del archivo
func GetGoogleTrendsFileService(idAsset primitive.ObjectID) (providers.GoogleTrendsFileSeries, *cmm.ErrorHandler) {
	path := googleTrendsFilePath(idAsset)

	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return providers.GoogleTrendsFileSeries{}, cmm.NewErrorHandler(err, "El asset no tiene un CSV de Google Trends", cmm.LevelError, "SOPRE016")
	}
	if err != nil {
		return providers.GoogleTrendsFileSeries{}, cmm.NewErrorHandler(err, "Error leyendo el CSV del asset", cmm.LevelFatal, "SOPRE017")
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return providers.GoogleTrendsFileSeries{}, cmm.NewErrorHandler(err, "Error leyendo el CSV del asset", cmm.LevelFatal, "SOPRE018")
	}

	series, parseErr := ParseGoogleTrendsCSVService(content, info.ModTime())
	if !parseErr.IsEmtpy() {
		return series, parseErr
	}

	series.IDAsset = idAsset.Hex()
	return series, cmm.NewEmptyErrorHandler()
}

// parseGoogleTrendsDate intenta leer la fecha con los formatos de Google Trends
func parseGoogleTrendsDate(text string) (time.Time, bool) {
	for _, layout := range googleTrendsDateLayouts {
		if date, err := time.Parse(layout, strings.TrimSpace(text)); err == nil {
			return date, true
		}
	}
	return time.Time{}, false
}

// parseGoogleTrendsCSVValue convierte el valor del CSV. Google escribe "<1" cuando el interes es casi nulo
func parseGoogleTrendsCSVValue(text string) (float64, *cmm.ErrorHandler) {
	text = strings.TrimSpace(text)
	if text == "<1" {
		return 0, cmm.NewEmptyErrorHandler()
	}

	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, cmm.NewErrorHandler(err, fmt.Sprintf("Valor invalido en el CSV: %q", text), cmm.LevelError, "SOPRE019")
	}

	return value, cmm.NewEmptyErrorHandler()
}

// googleTrendsDir carpeta donde se guardan los CSV
func googleTrendsDir() string {
	if dir := os.Getenv(cmm.GoogleTrendsDirEnv); dir != "" {
		return dir
	}
	return cmm.GoogleTrendsDefaultDir
}

// googleTrendsFilePath ruta del CSV del asset. El nombre sale del ObjectID, nunca del nombre subido
func googleTrendsFilePath(idAsset primitive.ObjectID) string {
	return filepath.Join(googleTrendsDir(), idAsset.Hex()+".csv")
}

// CreateTriggerService inserta un trigger nuevo y retorna su id
func CreateTriggerService(trigger models.TriggersModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	result, err := models.TriggersModel.InsertOne(ctx, trigger)
	if err != nil {
		// Si existe un indice unico sobre el tag, dos peticiones simultaneas con el mismo tag terminan aqui
		if mongo.IsDuplicateKeyError(err) {
			return "", cmm.NewErrorHandler(err, "Ya existe un trigger con el tag enviado.", cmm.LevelError, "SOPRE022")
		}

		return "", cmm.NewErrorHandler(err, err.Error(), cmm.LevelDatabase, "SOPRE023")
	}

	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE024")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// ConditionStatusChange nuevo status de una condicion que debe replicarse en las oportunidades
type ConditionStatusChange struct {
	IDCondition primitive.ObjectID
	NewStatus   cmm.CatalogStatus
}

// UpdateOpportunitiesConditionsStatusService replica el status de las condiciones en las oportunidades en curso.
// Recibe el ctx de la transaccion (SessionContext)
func UpdateOpportunitiesConditionsStatusService(ctx context.Context, changes []ConditionStatusChange) *cmm.ErrorHandler {
	if len(changes) == 0 {
		return cmm.NewEmptyErrorHandler()
	}

	now := time.Now().UTC()
	writes := make([]mongo.WriteModel, 0, len(changes))

	for _, c := range changes {
		filter := bson.M{
			"tag_status":              cmm.OpportunityStatusOngoing.Tag,
			"logical_delete":          false,
			"conditions.id_condition": c.IDCondition,
		}
		update := bson.M{
			"$set": bson.M{
				"conditions.$[cond].id_status":  c.NewStatus.ID,
				"conditions.$[cond].tag_status": c.NewStatus.Tag,
				"conditions.$[cond].status":     c.NewStatus.Name,
				"last_updated_at":               now,
			},
		}
		arrayFilters := options.ArrayFilters{Filters: []interface{}{bson.M{"cond.id_condition": c.IDCondition}}}

		writes = append(writes, mongo.NewUpdateManyModel().
			SetFilter(filter).
			SetUpdate(update).
			SetArrayFilters(arrayFilters))
	}

	if _, err := models.OpportunitiesModel.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false)); err != nil {
		return cmm.NewErrorHandler(err, "Error actualizando las condiciones de las oportunidades.", cmm.LevelDatabase, "SOPRE025")
	}

	return cmm.NewEmptyErrorHandler()
}

// completedOpportunitiesFilter oportunidades en curso, no expiradas, que tengan al menos una condicion
// y todas sus condiciones activas
func completedOpportunitiesFilter(now time.Time) bson.M {
	return bson.M{
		"tag_status":      cmm.OpportunityStatusOngoing.Tag,
		"logical_delete":  false,
		"expiration_date": bson.M{"$gt": now},
		"conditions.0":    bson.M{"$exists": true},
		"conditions": bson.M{
			"$not": bson.M{
				"$elemMatch": bson.M{"tag_status": bson.M{"$ne": cmm.GenericStatusActive.Tag}},
			},
		},
	}
}

// OpportunityActivation oportunidad que pasa a ACTIVE con el precio de mercado de su asset (nil si no se obtuvo)
type OpportunityActivation struct {
	IDOpportunity          primitive.ObjectID
	PriceActiveOpportunity *float64
}

// ActivateOpportunitiesService cambia a ACTIVE las oportunidades y guarda su precio de activacion. Cada oportunidad
// se vuelve a filtrar con completedOpportunitiesFilter, asi no se activa una que cambio desde que se listo
func ActivateOpportunitiesService(activations []OpportunityActivation, now time.Time) (int64, *cmm.ErrorHandler) {
	if len(activations) == 0 {
		return 0, cmm.NewEmptyErrorHandler()
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	writes := make([]mongo.WriteModel, 0, len(activations))
	for _, activation := range activations {
		filter := completedOpportunitiesFilter(now)
		filter["_id"] = activation.IDOpportunity

		update := bson.M{
			"$set": bson.M{
				"id_status":                cmm.OpportunityStatusActive.ID,
				"tag_status":               cmm.OpportunityStatusActive.Tag,
				"status":                   cmm.OpportunityStatusActive.Name,
				"price_active_opportunity": activation.PriceActiveOpportunity,
				"last_updated_at":          now,
			},
		}

		writes = append(writes, mongo.NewUpdateOneModel().SetFilter(filter).SetUpdate(update))
	}

	result, err := models.OpportunitiesModel.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false))
	if err != nil {
		return 0, cmm.NewErrorHandler(err, "Error activando las oportunidades.", cmm.LevelDatabase, "SOPRE026")
	}

	return result.ModifiedCount, cmm.NewEmptyErrorHandler()
}

// ReplaceTriggerService reemplaza un trigger en una transaccion: borra logicamente el anterior (STATUS-INACTIVE) e
// inserta el nuevo, que ya trae id_reference e id_reference_root. Retorna el id del trigger nuevo.
// Requiere que MongoDB sea un replica set
func ReplaceTriggerService(idPrevious primitive.ObjectID, trigger models.TriggersModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return "", cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE042")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())

	// El callback del driver debe retornar error nil para hacer COMMIT, cualquier otro valor hace ROLLBACK
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// A. Borramos el anterior. Si ya estaba borrado otra peticion lo reemplazo primero
		filter := bson.M{"_id": idPrevious, "logical_delete": false}
		update := bson.M{
			"$set": bson.M{
				"logical_delete":  true,
				"id_status":       cmm.GenericStatusInactive.ID,
				"tag_status":      cmm.GenericStatusInactive.Tag,
				"status":          cmm.GenericStatusInactive.Name,
				"last_updated_at": time.Now().UTC(),
			},
		}

		result, errUpdate := models.TriggersModel.UpdateOne(sessCtx, filter, update)
		if errUpdate != nil {
			return nil, cmm.NewErrorHandler(errUpdate, "Error borrando el trigger anterior.", cmm.LevelDatabase, "SOPRE043")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("trigger %s", idPrevious.Hex()), "El trigger ya fue actualizado o borrado.", cmm.LevelError, "SOPRE044")
		}

		// B. Insertamos el nuevo
		if _, errInsert := models.TriggersModel.InsertOne(sessCtx, trigger); errInsert != nil {
			if mongo.IsDuplicateKeyError(errInsert) {
				return nil, cmm.NewErrorHandler(errInsert, "Ya existe un trigger con el tag enviado.", cmm.LevelError, "SOPRE045")
			}

			return nil, cmm.NewErrorHandler(errInsert, errInsert.Error(), cmm.LevelDatabase, "SOPRE046")
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		// Conservamos el tracking code del paso que fallo dentro de la transaccion
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return "", handler
		}

		return "", cmm.NewErrorHandler(err, "Transaccion abortada reemplazando el trigger.", cmm.LevelDatabase, "SOPRE047")
	}

	return trigger.ID.Hex(), cmm.NewEmptyErrorHandler()
}

// Metodos HTTP permitidos para las APIs de las condiciones
var allowedConditionMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// BuildConditionHTTPRequestService construye la peticion de una condicion a partir de la API (plantilla generica)
// y los valores de los parametros enviados. Valida que los parametros existan en la API, que esten los requeridos,
// que respeten su tipo de dato y sus opciones STATIC, y que no reemplacen la data fija de la API.
// Los valores se colocan en query_data o body_data segun el data_location de la API
func BuildConditionHTTPRequestService(api models.ApisModelType, parameters map[string]string) (providers.HTTPRequestConfig, *cmm.ErrorHandler) {
	var config providers.HTTPRequestConfig

	// 1. Metodo y URL de la API
	method := strings.ToUpper(api.Method)
	if !slices.Contains(allowedConditionMethods, method) {
		return config, cmm.NewErrorHandler(fmt.Errorf("method %q", api.Method), fmt.Sprintf("La API tiene un metodo HTTP no soportado: %q", api.Method), cmm.LevelError, "SOPRE027")
	}

	parsedURL, err := url.Parse(api.URL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return config, cmm.NewErrorHandler(fmt.Errorf("url %q", api.URL), "La API no tiene una URL http o https valida", cmm.LevelError, "SOPRE028")
	}

	// 2. Parametros enviados que la API no acepta
	unknown := []string{}
	for name := range parameters {
		if !slices.ContainsFunc(api.Parameters, func(p models.ApiParameter) bool { return p.Name == name }) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return config, cmm.NewErrorHandler(fmt.Errorf("unknown parameters %v", unknown), fmt.Sprintf("La API no acepta los parametros: %s", strings.Join(unknown, ", ")), cmm.LevelError, "SOPRE029")
	}

	// 3. Data fija de la API, los parametros se agregan sobre ella
	data, errData := fixedDataToMap(api.Data)
	if !errData.IsEmtpy() {
		return config, errData
	}

	for _, parameter := range api.Parameters {
		value, exists := parameters[parameter.Name]
		if !exists && parameter.DefaultValue != nil {
			value, exists = *parameter.DefaultValue, true
		}
		if !exists {
			if parameter.IsRequired {
				return config, cmm.NewErrorHandler(fmt.Errorf("missing parameter %q", parameter.Name), fmt.Sprintf("El parametro %q es requerido", parameter.Name), cmm.LevelError, "SOPRE030")
			}
			continue
		}

		if _, fixed := data[parameter.Name]; fixed {
			return config, cmm.NewErrorHandler(fmt.Errorf("parameter %q is fixed data", parameter.Name), fmt.Sprintf("El parametro %q no puede reemplazar la data fija de la API", parameter.Name), cmm.LevelError, "SOPRE031")
		}

		typed, errValue := parseParameterValue(parameter, value)
		if !errValue.IsEmtpy() {
			return config, errValue
		}
		data[parameter.Name] = typed
	}

	// 4. Ubicamos la data segun el data_location. Una API sin data no necesita data_location
	location := strings.ToUpper(api.DataLocation)
	if len(data) > 0 {
		switch location {
		case cmm.ApiDataLocationQuery:
			query, errQuery := toQueryData(data)
			if !errQuery.IsEmtpy() {
				return config, errQuery
			}
			config.QueryData = query
		case cmm.ApiDataLocationBody:
			// ExecuteRequest no envia body en peticiones GET
			if method == http.MethodGet {
				return config, cmm.NewErrorHandler(nil, "Una API GET no puede enviar sus parametros por BODY", cmm.LevelError, "SOPRE032")
			}
			config.BodyData = data
		default:
			return config, cmm.NewErrorHandler(fmt.Errorf("data_location %q", api.DataLocation), "El data_location de la API debe ser QUERY o BODY", cmm.LevelError, "SOPRE033")
		}
	}

	// 5. Configuracion de la peticion de la API. Se copian los punteros para no compartir memoria con la API
	config.URL = api.URL
	config.Method = method
	config.DataLocation = location
	config.Headers = maps.Clone(api.Headers)
	config.TimeoutSeconds = api.TimeoutSeconds
	if api.Auth != nil {
		auth := *api.Auth
		auth.Value = "" // El secreto nunca se guarda, sale del secret_ref del proveedor
		config.Auth = &auth
	}
	if api.RetryPolicy != nil {
		retryPolicy := *api.RetryPolicy
		config.RetryPolicy = &retryPolicy
	}

	return config, cmm.NewEmptyErrorHandler()
}

// BuildConditionCallbackParametersService valida los parametros enviados para el callback: que el callback los acepte,
// que esten los requeridos (o tengan valor por defecto) y que respeten su tipo de dato. Retorna los valores tipados
// que se guardan en parameters_callback, {} si el callback no tiene parametros
func BuildConditionCallbackParametersService(callback providers.CallbackDefinition, parameters map[string]string) (map[string]any, *cmm.ErrorHandler) {
	result := map[string]any{}

	// 1. Parametros enviados que el callback no acepta
	unknown := []string{}
	for name := range parameters {
		if !slices.ContainsFunc(callback.Parameters, func(p providers.CallbackParameter) bool { return p.Name == name }) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return result, cmm.NewErrorHandler(fmt.Errorf("unknown callback parameters %v", unknown), fmt.Sprintf("El callback no acepta los parametros: %s", strings.Join(unknown, ", ")), cmm.LevelError, "SOPRE051")
	}

	// 2. Valores tipados, con el valor por defecto si no se envio
	for _, parameter := range callback.Parameters {
		value, exists := parameters[parameter.Name]
		if !exists && parameter.DefaultValue != nil {
			value, exists = *parameter.DefaultValue, true
		}
		if !exists {
			if parameter.IsRequired {
				return result, cmm.NewErrorHandler(fmt.Errorf("missing callback parameter %q", parameter.Name), fmt.Sprintf("El parametro %q del callback es requerido", parameter.Name), cmm.LevelError, "SOPRE052")
			}
			continue
		}

		// Los parametros del callback no tienen opciones, se validan como un parametro libre de API
		typed, errValue := parseParameterValue(models.ApiParameter{Name: parameter.Name, DataType: parameter.DataType}, value)
		if !errValue.IsEmtpy() {
			return result, errValue
		}

		// 3. Rango del valor numerico, si el callback lo define
		errRange := validateCallbackParameterRange(parameter, typed)
		if !errRange.IsEmtpy() {
			return result, errRange
		}
		result[parameter.Name] = typed
	}

	return result, cmm.NewEmptyErrorHandler()
}

// validateCallbackParameterRange valida que el valor ya tipado (int64 o float64) este dentro del rango inclusivo
// [min_value, max_value] del parametro. Los limites nil no se validan y los valores no numericos no tienen rango
func validateCallbackParameterRange(parameter providers.CallbackParameter, typed any) *cmm.ErrorHandler {
	var number float64
	switch value := typed.(type) {
	case float64:
		number = value
	case int64:
		number = float64(value)
	default:
		return cmm.NewEmptyErrorHandler()
	}

	belowMin := parameter.MinValue != nil && number < *parameter.MinValue
	aboveMax := parameter.MaxValue != nil && number > *parameter.MaxValue
	if belowMin || aboveMax {
		rangeText := callbackParameterRangeText(parameter)
		return cmm.NewErrorHandler(fmt.Errorf("parameter %q value %v not %s", parameter.Name, number, rangeText), fmt.Sprintf("El parametro %q del callback esta fuera del rango permitido (%s)", parameter.Name, rangeText), cmm.LevelError, "SOPRE053")
	}

	return cmm.NewEmptyErrorHandler()
}

// callbackParameterRangeText texto del rango del parametro para el mensaje de error (ej: "entre 0 y 100" o "mayor o igual a 0")
func callbackParameterRangeText(parameter providers.CallbackParameter) string {
	switch {
	case parameter.MinValue != nil && parameter.MaxValue != nil:
		return fmt.Sprintf("entre %v y %v", *parameter.MinValue, *parameter.MaxValue)
	case parameter.MinValue != nil:
		return fmt.Sprintf("mayor o igual a %v", *parameter.MinValue)
	default:
		return fmt.Sprintf("menor o igual a %v", *parameter.MaxValue)
	}
}

// parseParameterValue valida el valor segun el tipo de dato y las opciones del parametro. Retorna el valor con su tipo
// para que el body se envie con tipos JSON (5 y no "5")
func parseParameterValue(parameter models.ApiParameter, value string) (any, *cmm.ErrorHandler) {
	if parameter.Options != nil {
		switch parameter.Options.Source {
		case cmm.ApiParameterOptionsStatic:
			if !slices.ContainsFunc(parameter.Options.Values, func(o models.ApiParameterOption) bool { return o.Value == value }) {
				return nil, cmm.NewErrorHandler(fmt.Errorf("value %q not in options", value), fmt.Sprintf("El valor %q no es una opcion valida del parametro %q", value, parameter.Name), cmm.LevelError, "SOPRE034")
			}
		case cmm.ApiParameterOptionsApi:
			// TODO: las opciones vienen de otra API y no se consultan al crear la condicion
		default:
			return nil, cmm.NewErrorHandler(fmt.Errorf("options source %q", parameter.Options.Source), fmt.Sprintf("El parametro %q tiene un origen de opciones no soportado", parameter.Name), cmm.LevelError, "SOPRE035")
		}
	}

	var typed any
	var err error
	switch parameter.DataType {
	case cmm.ApiParameterTypeString:
		typed = value
	case cmm.ApiParameterTypeInteger:
		typed, err = strconv.ParseInt(value, 10, 64)
	case cmm.ApiParameterTypeFloat:
		typed, err = strconv.ParseFloat(value, 64)
	case cmm.ApiParameterTypeBoolean:
		typed, err = strconv.ParseBool(value)
	case cmm.ApiParameterTypeDate:
		// La fecha se envia como texto, solo se valida el formato
		_, err = time.Parse(time.DateOnly, value)
		typed = value
	default:
		return nil, cmm.NewErrorHandler(fmt.Errorf("data_type %q", parameter.DataType), fmt.Sprintf("El parametro %q tiene un tipo de dato no soportado", parameter.Name), cmm.LevelError, "SOPRE036")
	}

	if err != nil {
		return nil, cmm.NewErrorHandler(err, fmt.Sprintf("El valor %q del parametro %q no es de tipo %s", value, parameter.Name, parameter.DataType), cmm.LevelError, "SOPRE037")
	}

	return typed, cmm.NewEmptyErrorHandler()
}

// fixedDataToMap convierte la data fija de la API (leida de Mongo como interface{}) en un mapa nuevo
func fixedDataToMap(data any) (map[string]any, *cmm.ErrorHandler) {
	result := map[string]any{}

	switch value := data.(type) {
	case nil:
	case primitive.D:
		for _, element := range value {
			result[element.Key] = element.Value
		}
	case primitive.M:
		maps.Copy(result, value)
	case map[string]any:
		maps.Copy(result, value)
	case map[string]string:
		for key, val := range value {
			result[key] = val
		}
	default:
		return nil, cmm.NewErrorHandler(fmt.Errorf("data type %T", data), "La data fija de la API debe ser un objeto", cmm.LevelError, "SOPRE038")
	}

	return result, cmm.NewEmptyErrorHandler()
}

// toQueryData convierte la data a texto para enviarla por query. Solo acepta valores simples
func toQueryData(data map[string]any) (map[string]string, *cmm.ErrorHandler) {
	query := make(map[string]string, len(data))

	for key, value := range data {
		switch v := value.(type) {
		case string:
			query[key] = v
		case bool:
			query[key] = strconv.FormatBool(v)
		case int:
			query[key] = strconv.Itoa(v)
		case int32:
			query[key] = strconv.FormatInt(int64(v), 10)
		case int64:
			query[key] = strconv.FormatInt(v, 10)
		case float64:
			query[key] = strconv.FormatFloat(v, 'f', -1, 64)
		default:
			return nil, cmm.NewErrorHandler(fmt.Errorf("query value %q of type %T", key, value), fmt.Sprintf("El valor de %q no se puede enviar por QUERY", key), cmm.LevelError, "SOPRE039")
		}
	}

	return query, cmm.NewEmptyErrorHandler()
}

// ---------- Combinaciones imposibles de condiciones: el trigger nunca pasaria a ACTIVE ----------

// exclusiveConditionZones callbacks que leen la misma serie y son excluyentes entre si: mismo grupo y zona distinta
var exclusiveConditionZones = map[string][2]string{
	"FearAndGreedExtremeFear":  {"FEAR_AND_GREED", "EXTREME_FEAR"},
	"FearAndGreedFear":         {"FEAR_AND_GREED", "FEAR"},
	"FearAndGreedNeutral":      {"FEAR_AND_GREED", "NEUTRAL"},
	"FearAndGreedGreed":        {"FEAR_AND_GREED", "GREED"},
	"FearAndGreedExtremeGreed": {"FEAR_AND_GREED", "EXTREME_GREED"},
	"FedNextMeetingCutLikely":  {"FED_NEXT_MEETING", "CUT"},
	"FedNextMeetingHoldLikely": {"FED_NEXT_MEETING", "HOLD"},
	"FedNextMeetingHikeLikely": {"FED_NEXT_MEETING", "HIKE"},
	"GoogleTrendsHigh":         {"GOOGLE_TRENDS", "HIGH"},
	"GoogleTrendsLow":          {"GOOGLE_TRENDS", "LOW"},
	"GoogleTrendsFileHigh":     {"GOOGLE_TRENDS_FILE", "HIGH"},
	"GoogleTrendsFileLow":      {"GOOGLE_TRENDS_FILE", "LOW"},
	"GoogleTrendsFileNewMax":   {"GOOGLE_TRENDS_FILE_EXTREME", "MAX"},
	"GoogleTrendsFileNewMin":   {"GOOGLE_TRENDS_FILE_EXTREME", "MIN"},
	"FredSeriesRising":         {"FRED_SLOPE", "RISING"},
	"FredSeriesFalling":        {"FRED_SLOPE", "FALLING"},
}

// conditionThresholdRule callback de umbral (estricto: > o <). mirror indica que la serie es 100 - serie del grupo
// (OTHERS2 = 100 - BTC.D), asi "OTHERS2 > x" equivale a "BTC.D < 100 - x"
type conditionThresholdRule struct {
	group   string
	isAbove bool
	mirror  bool
	fixed   *float64 // umbral fijo del callback, nil si viene en parameters_callback.threshold
}

var btcDominanceFixedThreshold = 60.0

var conditionThresholdRules = map[string]conditionThresholdRule{
	"FearAndGreedAbove":     {group: "FEAR_AND_GREED", isAbove: true},
	"FearAndGreedBelow":     {group: "FEAR_AND_GREED", isAbove: false},
	"BtcDominanceAbove":     {group: "BTC_DOMINANCE", isAbove: true},
	"BtcDominanceBelow":     {group: "BTC_DOMINANCE", isAbove: false},
	"BtcDominanceAbove60":   {group: "BTC_DOMINANCE", isAbove: true, fixed: &btcDominanceFixedThreshold},
	"Others2DominanceAbove": {group: "BTC_DOMINANCE", isAbove: true, mirror: true},
	"Others2DominanceBelow": {group: "BTC_DOMINANCE", isAbove: false, mirror: true},
	"Others3DominanceAbove": {group: "OTHERS3_DOMINANCE", isAbove: true},
	"Others3DominanceBelow": {group: "OTHERS3_DOMINANCE", isAbove: false},
	"UsdtDominanceAbove":    {group: "USDT_DOMINANCE", isAbove: true},
	"UsdtDominanceBelow":    {group: "USDT_DOMINANCE", isAbove: false},
}

// conditionBound limite ya normalizado al grupo: value > limit (isAbove) o value < limit
type conditionBound struct {
	isAbove bool
	limit   float64
}

// FindIncompatibleConditionsService busca pares de condiciones de un trigger que no pueden ser true a la vez (zonas
// excluyentes de la misma serie o umbrales sin rango) o que estan repetidas. Retorna un texto por par, [] si no hay
func FindIncompatibleConditionsService(conditions []models.ConditionsModelType) []string {
	problems := []string{}
	for i := 0; i < len(conditions); i++ {
		for j := i + 1; j < len(conditions); j++ {
			problem := conditionPairProblem(conditions[i], conditions[j])
			if problem != "" {
				problems = append(problems, fmt.Sprintf("%s (%s) y %s (%s): %s", conditions[i].Tag, conditions[i].ID.Hex(), conditions[j].Tag, conditions[j].ID.Hex(), problem))
			}
		}
	}
	return problems
}

func conditionPairProblem(a, b models.ConditionsModelType) string {
	// Las condiciones de webhook no tienen API ni callback que comparar: dos de ellas no son la misma condicion
	if a.IsWebhookOnly || b.IsWebhookOnly {
		return ""
	}

	if a.CallbackFunction == b.CallbackFunction && sameConditionSource(a, b) && reflect.DeepEqual(a.ParametersCallback, b.ParametersCallback) {
		return "son la misma condicion"
	}

	zoneA, okA := exclusiveConditionZones[a.CallbackFunction]
	zoneB, okB := exclusiveConditionZones[b.CallbackFunction]
	if okA && okB && zoneA[0] == zoneB[0] && zoneA[1] != zoneB[1] && sameConditionSource(a, b) {
		return "son excluyentes, nunca se cumplen a la vez"
	}

	// Las dominancias salen de la misma respuesta (CoinMarketCap global) aunque el callback sea distinto
	groupA, boundA, okA := conditionThresholdBound(a)
	groupB, boundB, okB := conditionThresholdBound(b)
	if !okA || !okB || groupA != groupB || !sameConditionSource(a, b) || boundA.isAbove == boundB.isAbove {
		return ""
	}
	above, below := boundA, boundB
	if !boundA.isAbove {
		above, below = boundB, boundA
	}
	if below.limit <= above.limit {
		return fmt.Sprintf("piden un valor > %v y < %v a la vez", above.limit, below.limit)
	}
	return ""
}

// sameConditionSource dos condiciones leen la misma serie si piden lo mismo a la misma API
func sameConditionSource(a, b models.ConditionsModelType) bool {
	if a.IDApi != b.IDApi {
		return false
	}
	ra, rb := a.HttpRequest, b.HttpRequest
	return ra.URL == rb.URL && ra.Method == rb.Method &&
		reflect.DeepEqual(ra.QueryData, rb.QueryData) && reflect.DeepEqual(ra.BodyData, rb.BodyData)
}

func conditionThresholdBound(c models.ConditionsModelType) (string, conditionBound, bool) {
	rule, exists := conditionThresholdRules[c.CallbackFunction]
	if !exists {
		return "", conditionBound{}, false
	}

	threshold, ok := 0.0, true
	if rule.fixed != nil {
		threshold = *rule.fixed
	} else {
		threshold, ok = numberToFloat(c.ParametersCallback["threshold"])
	}
	if !ok {
		return "", conditionBound{}, false
	}

	bound := conditionBound{isAbove: rule.isAbove, limit: threshold}
	if rule.mirror {
		bound = conditionBound{isAbove: !rule.isAbove, limit: 100 - threshold}
	}
	return rule.group, bound, true
}

// numberToFloat convierte los numeros que guarda parameters_callback (int64/float64 al crear, int32 al leer de Mongo)
func numberToFloat(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int32:
		return float64(number), true
	case int64:
		return float64(number), true
	}
	return 0, false
}

// ---------- Agentes: cola de tesis, corridas y revision ----------

// CreateAgentThesisService inserta una tesis en la cola de los agentes
func CreateAgentThesisService(thesis models.AgentThesesModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	result, err := models.AgentThesesModel.InsertOne(ctx, thesis)
	if err != nil {
		return "", cmm.NewErrorHandler(err, err.Error(), cmm.LevelDatabase, "SOPRE054")
	}

	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE055")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// DeleteAgentThesisService borra logicamente una tesis que sigue pendiente
func DeleteAgentThesisService(idThesis primitive.ObjectID, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": idThesis, "tag_status": cmm.AgentThesisStatusPending.Tag, "logical_delete": false}
	update := bson.M{"$set": bson.M{"logical_delete": true, "last_updated_at": now}}

	result, err := models.AgentThesesModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error borrando la tesis.", cmm.LevelDatabase, "SOPRE056")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("thesis %s", idThesis.Hex()), "La tesis ya fue tomada por una corrida o borrada.", cmm.LevelError, "SOPRE057")
	}

	return cmm.NewEmptyErrorHandler()
}

// ClaimAgentThesesService toma hasta AgentThesesPerRun tesis, las mas antiguas primero (FIFO), y las pasa a PROCESSING.
// Tambien retoma las que quedaron en PROCESSING por mas de AgentThesisClaimTimeout (corridas que fallaron sin cerrar).
// Cada tesis se toma con un FindOneAndUpdate atomico para que dos corridas no procesen la misma
func ClaimAgentThesesService(now time.Time) ([]models.AgentThesesModelType, *cmm.ErrorHandler) {
	claimed := make([]models.AgentThesesModelType, 0, cmm.AgentThesesPerRun)

	filter := bson.M{
		"logical_delete": false,
		"$or": []bson.M{
			{"tag_status": cmm.AgentThesisStatusPending.Tag},
			{"tag_status": cmm.AgentThesisStatusProcessing.Tag, "claimed_at": bson.M{"$lt": now.Add(-cmm.AgentThesisClaimTimeout)}},
		},
	}
	update := bson.M{"$set": bson.M{
		"id_status":       cmm.AgentThesisStatusProcessing.ID,
		"tag_status":      cmm.AgentThesisStatusProcessing.Tag,
		"status":          cmm.AgentThesisStatusProcessing.Name,
		"claimed_at":      now,
		"last_updated_at": now,
	}}
	opts := options.FindOneAndUpdate().
		SetSort(bson.D{{Key: "created_date", Value: 1}, {Key: "_id", Value: 1}}).
		SetReturnDocument(options.After)

	for len(claimed) < cmm.AgentThesesPerRun {
		ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
		var thesis models.AgentThesesModelType
		err := models.AgentThesesModel.FindOneAndUpdate(ctx, filter, update, opts).Decode(&thesis)
		cancel()
		if err == mongo.ErrNoDocuments {
			break
		}
		if err != nil {
			return claimed, cmm.NewErrorHandler(err, "Error tomando las tesis de la cola.", cmm.LevelDatabase, "SOPRE058")
		}
		claimed = append(claimed, thesis)
	}

	return claimed, cmm.NewEmptyErrorHandler()
}

// CreateAgentRunService inserta la corrida de una tesis
func CreateAgentRunService(run models.AgentRunsModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	result, err := models.AgentRunsModel.InsertOne(ctx, run)
	if err != nil {
		return "", cmm.NewErrorHandler(err, err.Error(), cmm.LevelDatabase, "SOPRE059")
	}

	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE060")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// AgentRunFinish resultado con el que se cierra una corrida
type AgentRunFinish struct {
	IDRun        primitive.ObjectID
	IDThesis     primitive.ObjectID
	Status       cmm.CatalogStatus
	Steps        []models.AgentRunStep
	IDConditions []primitive.ObjectID
	IDTrigger    *primitive.ObjectID
	Error        *string
	// La tesis vuelve a la cola (PENDING) en vez de quedar PROCESSED, ej: se acabo el uso del plan de Claude
	Requeue bool
}

// FinishAgentRunService cierra la corrida y su tesis en una transaccion
func FinishAgentRunService(finish AgentRunFinish, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE061")
	}
	defer session.EndSession(ctx)

	thesisStatus := cmm.AgentThesisStatusProcessed
	if finish.Requeue {
		thesisStatus = cmm.AgentThesisStatusPending
	}

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// A. Cerramos la corrida si sigue en ejecucion
		runFilter := bson.M{"_id": finish.IDRun, "tag_status": cmm.AgentRunStatusRunning.Tag, "logical_delete": false}
		runUpdate := bson.M{"$set": bson.M{
			"id_status":       finish.Status.ID,
			"tag_status":      finish.Status.Tag,
			"status":          finish.Status.Name,
			"steps":           finish.Steps,
			"id_conditions":   finish.IDConditions,
			"id_trigger":      finish.IDTrigger,
			"error":           finish.Error,
			"finished_at":     now,
			"last_updated_at": now,
		}}
		result, errUpdate := models.AgentRunsModel.UpdateOne(sessCtx, runFilter, runUpdate)
		if errUpdate != nil {
			return nil, cmm.NewErrorHandler(errUpdate, "Error cerrando la corrida.", cmm.LevelDatabase, "SOPRE062")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("run %s", finish.IDRun.Hex()), "La corrida ya fue cerrada.", cmm.LevelError, "SOPRE063")
		}

		// B. La tesis queda procesada o vuelve a la cola. Si otra corrida ya la retomo no se toca
		thesisFilter := bson.M{"_id": finish.IDThesis, "tag_status": cmm.AgentThesisStatusProcessing.Tag, "logical_delete": false}
		thesisSet := bson.M{
			"id_status":       thesisStatus.ID,
			"tag_status":      thesisStatus.Tag,
			"status":          thesisStatus.Name,
			"last_updated_at": now,
		}
		if finish.Requeue {
			thesisSet["claimed_at"] = nil
		}
		if _, errThesis := models.AgentThesesModel.UpdateOne(sessCtx, thesisFilter, bson.M{"$set": thesisSet}); errThesis != nil {
			return nil, cmm.NewErrorHandler(errThesis, "Error actualizando la tesis.", cmm.LevelDatabase, "SOPRE064")
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Error en la transaccion de la corrida.", cmm.LevelDatabase, "SOPRE065")
	}

	return cmm.NewEmptyErrorHandler()
}

// AgentTriggerJudgement veredicto del Financial Judge sobre un trigger que espera al agente financiero
type AgentTriggerJudgement struct {
	IDRun     primitive.ObjectID
	IDTrigger primitive.ObjectID
	Decision  string
	// Pasos del juez y, con CHANGES_REQUESTED, los de los agentes que corrigieron el trigger
	Steps []models.AgentRunStep
	// Revision que queda en la corrida al rechazar o pedir cambios (el comentario del juez), nil al aprobar
	Review *models.AgentRunReview
	// Trigger corregido (solo CHANGES_REQUESTED): la corrida pasa a apuntar a el
	IDNewTrigger *primitive.ObjectID
	// Condiciones que crearon los agentes al corregir el trigger
	IDConditions []primitive.ObjectID
}

// JudgeAgentTriggerService aplica el veredicto del Financial Judge en una transaccion. APPROVED deja el trigger
// pendiente de aprobacion del super usuario; REJECTED y CHANGES_REQUESTED lo dejan no aprobado (se conserva para el
// historial de los agentes). Los pasos y la revision se guardan en la corrida y, con CHANGES_REQUESTED, la corrida
// apunta al trigger corregido. Sus condiciones no se tocan: el trigger corregido puede seguir usandolas
func JudgeAgentTriggerService(judgement AgentTriggerJudgement, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE151")
	}
	defer session.EndSession(ctx)

	status := cmm.GenericStatusNotApproved
	if judgement.Decision == cmm.AgentJudgeDecisionApproved {
		status = cmm.GenericStatusPendingForApprove
	}

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// A. El trigger, solo si sigue esperando al agente financiero (el super usuario pudo revisarlo antes)
		triggerFilter := bson.M{"_id": judgement.IDTrigger, "tag_status": cmm.GenericStatusPendingFinancialAgent.Tag, "logical_delete": false}
		triggerSet := bson.M{"id_status": status.ID, "tag_status": status.Tag, "status": status.Name, "last_updated_at": now}
		result, errTrigger := models.TriggersModel.UpdateOne(sessCtx, triggerFilter, bson.M{"$set": triggerSet})
		if errTrigger != nil {
			return nil, cmm.NewErrorHandler(errTrigger, "Error guardando el veredicto en el trigger.", cmm.LevelDatabase, "SOPRE152")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("trigger %s", judgement.IDTrigger.Hex()), "El trigger ya no espera al agente financiero.", cmm.LevelError, "SOPRE153")
		}

		// B. La corrida que lo creo: pasos, revision y, si se corrigio, el trigger nuevo y sus condiciones
		push := bson.M{"steps": bson.M{"$each": judgement.Steps}}
		if judgement.Review != nil {
			push["reviews"] = *judgement.Review
		}
		update := bson.M{"$push": push, "$set": bson.M{"last_updated_at": now}}
		if judgement.IDNewTrigger != nil {
			update["$set"] = bson.M{"last_updated_at": now, "id_trigger": *judgement.IDNewTrigger}
		}
		if len(judgement.IDConditions) > 0 {
			update["$addToSet"] = bson.M{"id_conditions": bson.M{"$each": judgement.IDConditions}}
		}
		runFilter := bson.M{"_id": judgement.IDRun, "id_trigger": judgement.IDTrigger, "logical_delete": false}
		runResult, errRun := models.AgentRunsModel.UpdateOne(sessCtx, runFilter, update)
		if errRun != nil {
			return nil, cmm.NewErrorHandler(errRun, "Error guardando el veredicto en la corrida de los agentes.", cmm.LevelDatabase, "SOPRE154")
		}
		if runResult.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("run %s", judgement.IDRun.Hex()), "La corrida ya no apunta al trigger.", cmm.LevelError, "SOPRE155")
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Error en la transaccion del veredicto.", cmm.LevelDatabase, "SOPRE156")
	}

	return cmm.NewEmptyErrorHandler()
}

// reviewSet campos que cambia la revision. Aprobado queda con el status approvedStatus; rechazado queda NOT-APPROVED
// (sin borrado logico, se conserva para el historial de los agentes)
func reviewSet(approve bool, approvedStatus cmm.CatalogStatus, now time.Time) bson.M {
	status := approvedStatus
	if !approve {
		status = cmm.GenericStatusNotApproved
	}
	return bson.M{
		"id_status":       status.ID,
		"tag_status":      status.Tag,
		"status":          status.Name,
		"last_updated_at": now,
	}
}

// pushAgentRunReview agrega la revision a la corrida que creo la condicion o el trigger (runFilter), dentro de la
// transaccion de la revision. Si ninguna corrida coincide no es error: la revision de la entidad ya quedo hecha
func pushAgentRunReview(sessCtx mongo.SessionContext, runFilter bson.M, review models.AgentRunReview) *cmm.ErrorHandler {
	runFilter["logical_delete"] = false
	update := bson.M{
		"$push": bson.M{"reviews": review},
		"$set":  bson.M{"last_updated_at": review.ReviewedAt},
	}

	result, err := models.AgentRunsModel.UpdateOne(sessCtx, runFilter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error guardando la revision en la corrida de los agentes.", cmm.LevelDatabase, "SOPRE141")
	}
	if result.MatchedCount == 0 {
		log.Printf("[WARN] La revision de %s %s no tiene corrida de agentes donde guardarse", review.Entity, review.IDEntity.Hex())
	}

	return cmm.NewEmptyErrorHandler()
}

// ReviewConditionService aprueba o rechaza una condicion pendiente de aprobacion en una transaccion y guarda la
// revision (con su comentario) en la corrida de los agentes que la creo. Aprobada pasa a inactiva (aun no se cumple) y
// el cronjob la evalua en el siguiente ciclo
func ReviewConditionService(idCondition primitive.ObjectID, approve bool, review models.AgentRunReview, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE142")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// A. La condicion
		filter := bson.M{"_id": idCondition, "tag_status": cmm.GenericStatusPendingForApprove.Tag, "logical_delete": false}
		set := reviewSet(approve, cmm.GenericStatusInactive, now)
		set["next_execution_at"] = now

		result, errUpdate := models.ConditionsModel.UpdateOne(sessCtx, filter, bson.M{"$set": set})
		if errUpdate != nil {
			return nil, cmm.NewErrorHandler(errUpdate, "Error revisando la condicion.", cmm.LevelDatabase, "SOPRE066")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("condition %s", idCondition.Hex()), "La condicion ya fue revisada o borrada.", cmm.LevelError, "SOPRE067")
		}

		// B. La revision en la corrida que la creo
		if errReview := pushAgentRunReview(sessCtx, bson.M{"id_conditions": idCondition}, review); !errReview.IsEmtpy() {
			return nil, errReview
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Error en la transaccion de la revision de la condicion.", cmm.LevelDatabase, "SOPRE143")
	}

	return cmm.NewEmptyErrorHandler()
}

// ReviewTriggerService aprueba o rechaza un trigger pendiente de aprobacion en una transaccion. Aprobado queda activo
// y tambien se aprueban sus condiciones pendientes (idConditions) para que pueda activarse. Rechazado queda NOT-APPROVED.
// La revision (con su comentario) se guarda en la corrida de los agentes que creo el trigger
func ReviewTriggerService(idTrigger primitive.ObjectID, approve bool, idConditions []primitive.ObjectID, review models.AgentRunReview, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE068")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// A. El trigger
		pending := []string{cmm.GenericStatusPendingFinancialAgent.Tag, cmm.GenericStatusPendingForApprove.Tag}
		filter := bson.M{"_id": idTrigger, "tag_status": bson.M{"$in": pending}, "logical_delete": false}
		set := reviewSet(approve, cmm.GenericStatusActive, now)
		result, errUpdate := models.TriggersModel.UpdateOne(sessCtx, filter, bson.M{"$set": set})
		if errUpdate != nil {
			return nil, cmm.NewErrorHandler(errUpdate, "Error revisando el trigger.", cmm.LevelDatabase, "SOPRE069")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("trigger %s", idTrigger.Hex()), "El trigger ya fue revisado o borrado.", cmm.LevelError, "SOPRE070")
		}

		// B. La revision en la corrida que lo creo
		if errReview := pushAgentRunReview(sessCtx, bson.M{"id_trigger": idTrigger}, review); !errReview.IsEmtpy() {
			return nil, errReview
		}

		// C. Sus condiciones pendientes, solo al aprobar
		if !approve || len(idConditions) == 0 {
			return nil, nil
		}
		conditionsFilter := bson.M{"_id": bson.M{"$in": idConditions}, "tag_status": cmm.GenericStatusPendingForApprove.Tag, "logical_delete": false}
		conditionsSet := reviewSet(true, cmm.GenericStatusInactive, now)
		conditionsSet["next_execution_at"] = now
		if _, errConditions := models.ConditionsModel.UpdateMany(sessCtx, conditionsFilter, bson.M{"$set": conditionsSet}); errConditions != nil {
			return nil, cmm.NewErrorHandler(errConditions, "Error aprobando las condiciones del trigger.", cmm.LevelDatabase, "SOPRE071")
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Error en la transaccion de la revision.", cmm.LevelDatabase, "SOPRE072")
	}

	return cmm.NewEmptyErrorHandler()
}

// ---------- Propuestas de la empresa de agentes ----------

// CreateAgentProposalService inserta una propuesta pendiente de revision
func CreateAgentProposalService(proposal models.AgentProposalsModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	result, err := models.AgentProposalsModel.InsertOne(ctx, proposal)
	if err != nil {
		return "", cmm.NewErrorHandler(err, err.Error(), cmm.LevelDatabase, "SOPRE144")
	}

	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE145")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// CreateAgentCompanyRunService guarda la corrida terminada de la empresa de agentes
func CreateAgentCompanyRunService(run models.AgentCompanyRunsModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	result, err := models.AgentCompanyRunsModel.InsertOne(ctx, run)
	if err != nil {
		return "", cmm.NewErrorHandler(err, "Error guardando la corrida de la empresa de agentes.", cmm.LevelDatabase, "SOPRE148")
	}

	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE149")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// ReviewAgentProposalService aprueba o rechaza una propuesta pendiente y guarda el comentario de la revision. Aprobarla
// solo cambia su status, lo que propone se hace aparte
func ReviewAgentProposalService(idProposal primitive.ObjectID, approve bool, comment string, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	status := cmm.AgentProposalStatusApproved
	if !approve {
		status = cmm.AgentProposalStatusRejected
	}

	filter := bson.M{"_id": idProposal, "tag_status": cmm.AgentProposalStatusPending.Tag, "logical_delete": false}
	update := bson.M{"$set": bson.M{
		"id_status":       status.ID,
		"tag_status":      status.Tag,
		"status":          status.Name,
		"review_comment":  comment,
		"reviewed_at":     now,
		"last_updated_at": now,
	}}

	result, err := models.AgentProposalsModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error revisando la propuesta.", cmm.LevelDatabase, "SOPRE146")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("proposal %s", idProposal.Hex()), "La propuesta ya fue revisada o borrada.", cmm.LevelError, "SOPRE147")
	}

	return cmm.NewEmptyErrorHandler()
}

// ---------- Eliminar y revivir condiciones y triggers ----------

// Status que se pueden eliminar: los pendientes y rechazados se manejan con la revision
var deletableStatusTags = []string{cmm.GenericStatusActive.Tag, cmm.GenericStatusInactive.Tag}

// DeadCascadeResult lo que arrastro eliminar una condicion o un trigger
type DeadCascadeResult struct {
	DeadTriggers          int64
	CanceledOpportunities int64
}

// deadSet campos para dejar una condicion o un trigger en STATUS-DEAD (sin borrado logico, se puede revivir)
func deadSet(now time.Time) bson.M {
	return bson.M{
		"id_status":       cmm.GenericStatusDead.ID,
		"tag_status":      cmm.GenericStatusDead.Tag,
		"status":          cmm.GenericStatusDead.Name,
		"last_updated_at": now,
	}
}

// triggerChainIDsService ids de todas las versiones (tambien las reemplazadas) de las cadenas con esas raices.
// Recibe el ctx de la transaccion
func triggerChainIDsService(sessCtx mongo.SessionContext, roots []primitive.ObjectID) ([]primitive.ObjectID, *cmm.ErrorHandler) {
	ids := make([]primitive.ObjectID, 0)
	if len(roots) == 0 {
		return ids, cmm.NewEmptyErrorHandler()
	}

	filter := bson.M{"$or": []bson.M{
		{"_id": bson.M{"$in": roots}},
		{"id_reference_root": bson.M{"$in": roots}},
	}}
	opts := options.Find().SetProjection(bson.M{"_id": 1})

	cursor, err := models.TriggersModel.Find(sessCtx, filter, opts)
	if err != nil {
		return ids, cmm.NewErrorHandler(err, "Error consultando las versiones de los triggers.", cmm.LevelDatabase, "SOPRE123")
	}
	defer cursor.Close(sessCtx)

	var versions []models.TriggersModelType
	if err = cursor.All(sessCtx, &versions); err != nil {
		return ids, cmm.NewErrorHandler(err, "Error decodificando las versiones de los triggers.", cmm.LevelDatabase, "SOPRE124")
	}
	for _, version := range versions {
		ids = append(ids, version.ID)
	}

	return ids, cmm.NewEmptyErrorHandler()
}

// cancelDeletedOpportunitiesService cancela con la razon CANCEL-DELETED las oportunidades en curso que cumplan match.
// Las activas siguen su ciclo de vida. price_achieved queda null porque nunca se activaron. Recibe el ctx de la
// transaccion
func cancelDeletedOpportunitiesService(sessCtx mongo.SessionContext, match bson.M, now time.Time) (int64, *cmm.ErrorHandler) {
	filter := bson.M{
		"tag_status":     cmm.OpportunityStatusOngoing.Tag,
		"logical_delete": false,
		"$and":           []bson.M{match},
	}
	update := bson.M{
		"$set": bson.M{
			"id_status":         cmm.OpportunityStatusCanceled.ID,
			"tag_status":        cmm.OpportunityStatusCanceled.Tag,
			"status":            cmm.OpportunityStatusCanceled.Name,
			"id_cancel":         cmm.CancelReasonDeleted.ID,
			"tag_cancel_reason": cmm.CancelReasonDeleted.Tag,
			"cancel_reason":     cmm.CancelReasonDeleted.Name,
			"last_updated_at":   now,
		},
	}

	result, err := models.OpportunitiesModel.UpdateMany(sessCtx, filter, update)
	if err != nil {
		return 0, cmm.NewErrorHandler(err, "Error cancelando las oportunidades en curso.", cmm.LevelDatabase, "SOPRE125")
	}

	return result.ModifiedCount, cmm.NewEmptyErrorHandler()
}

// DeleteConditionService elimina una condicion activa o inactiva en una transaccion (STATUS-DEAD): tambien elimina los
// triggers activos o inactivos que la usan y cancela las oportunidades en curso que la usan o que son de esos triggers
// (todas sus versiones). Los triggers pendientes de aprobacion no se tocan: aprobarlos queda bloqueado por la condicion
// eliminada. Requiere que MongoDB sea un replica set
func DeleteConditionService(idCondition primitive.ObjectID, now time.Time) (DeadCascadeResult, *cmm.ErrorHandler) {
	var cascade DeadCascadeResult

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cascade, cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE126")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// El callback se puede reintentar: reiniciamos el resultado
		cascade = DeadCascadeResult{}

		// A. La condicion. Si cambio de status desde la validacion no se elimina
		filter := bson.M{"_id": idCondition, "tag_status": bson.M{"$in": deletableStatusTags}, "logical_delete": false}
		result, errUpdate := models.ConditionsModel.UpdateOne(sessCtx, filter, bson.M{"$set": deadSet(now)})
		if errUpdate != nil {
			return nil, cmm.NewErrorHandler(errUpdate, "Error eliminando la condicion.", cmm.LevelDatabase, "SOPRE127")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("condition %s", idCondition.Hex()), "La condicion ya fue eliminada o cambio de status.", cmm.LevelError, "SOPRE128")
		}

		// B. Los triggers vigentes que la usan
		triggersFilter := bson.M{"conditions.id_condition": idCondition, "tag_status": bson.M{"$in": deletableStatusTags}, "logical_delete": false}
		cursor, errFind := models.TriggersModel.Find(sessCtx, triggersFilter, options.Find().SetProjection(bson.M{"_id": 1, "id_reference_root": 1}))
		if errFind != nil {
			return nil, cmm.NewErrorHandler(errFind, "Error consultando los triggers de la condicion.", cmm.LevelDatabase, "SOPRE129")
		}
		var triggers []models.TriggersModelType
		if errDecode := cursor.All(sessCtx, &triggers); errDecode != nil {
			return nil, cmm.NewErrorHandler(errDecode, "Error decodificando los triggers de la condicion.", cmm.LevelDatabase, "SOPRE130")
		}

		idTriggers := make([]primitive.ObjectID, 0, len(triggers))
		roots := make([]primitive.ObjectID, 0, len(triggers))
		for _, trigger := range triggers {
			idTriggers = append(idTriggers, trigger.ID)
			roots = append(roots, models.TriggerReferenceRoot(trigger))
		}

		// C. Eliminamos esos triggers
		if len(idTriggers) > 0 {
			resultTriggers, errTriggers := models.TriggersModel.UpdateMany(sessCtx, bson.M{"_id": bson.M{"$in": idTriggers}}, bson.M{"$set": deadSet(now)})
			if errTriggers != nil {
				return nil, cmm.NewErrorHandler(errTriggers, "Error eliminando los triggers de la condicion.", cmm.LevelDatabase, "SOPRE131")
			}
			cascade.DeadTriggers = resultTriggers.ModifiedCount
		}

		// D. Oportunidades en curso de la condicion o de cualquier version de esos triggers
		chain, errChain := triggerChainIDsService(sessCtx, roots)
		if !errChain.IsEmtpy() {
			return nil, errChain
		}
		match := bson.M{"$or": []bson.M{
			{"conditions.id_condition": idCondition},
			{"id_trigger": bson.M{"$in": chain}},
		}}
		canceled, errCancel := cancelDeletedOpportunitiesService(sessCtx, match, now)
		if !errCancel.IsEmtpy() {
			return nil, errCancel
		}
		cascade.CanceledOpportunities = canceled

		return nil, nil
	}, txnOpts)
	if err != nil {
		// Conservamos el tracking code del paso que fallo dentro de la transaccion
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return DeadCascadeResult{}, handler
		}
		return DeadCascadeResult{}, cmm.NewErrorHandler(err, "Transaccion abortada eliminando la condicion.", cmm.LevelDatabase, "SOPRE132")
	}

	return cascade, cmm.NewEmptyErrorHandler()
}

// DeleteTriggerService elimina un trigger activo o inactivo en una transaccion (STATUS-DEAD) y cancela las oportunidades
// en curso de todas sus versiones. Requiere que MongoDB sea un replica set
func DeleteTriggerService(trigger models.TriggersModelType, now time.Time) (DeadCascadeResult, *cmm.ErrorHandler) {
	var cascade DeadCascadeResult

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cascade, cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE133")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// El callback se puede reintentar: reiniciamos el resultado
		cascade = DeadCascadeResult{}

		// A. El trigger. Si cambio de status o lo reemplazaron desde la validacion no se elimina
		filter := bson.M{"_id": trigger.ID, "tag_status": bson.M{"$in": deletableStatusTags}, "logical_delete": false}
		result, errUpdate := models.TriggersModel.UpdateOne(sessCtx, filter, bson.M{"$set": deadSet(now)})
		if errUpdate != nil {
			return nil, cmm.NewErrorHandler(errUpdate, "Error eliminando el trigger.", cmm.LevelDatabase, "SOPRE134")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("trigger %s", trigger.ID.Hex()), "El trigger ya fue eliminado, reemplazado o cambio de status.", cmm.LevelError, "SOPRE135")
		}
		cascade.DeadTriggers = result.ModifiedCount

		// B. Oportunidades en curso de cualquier version del trigger
		chain, errChain := triggerChainIDsService(sessCtx, []primitive.ObjectID{models.TriggerReferenceRoot(trigger)})
		if !errChain.IsEmtpy() {
			return nil, errChain
		}
		canceled, errCancel := cancelDeletedOpportunitiesService(sessCtx, bson.M{"id_trigger": bson.M{"$in": chain}}, now)
		if !errCancel.IsEmtpy() {
			return nil, errCancel
		}
		cascade.CanceledOpportunities = canceled

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return DeadCascadeResult{}, handler
		}
		return DeadCascadeResult{}, cmm.NewErrorHandler(err, "Transaccion abortada eliminando el trigger.", cmm.LevelDatabase, "SOPRE136")
	}

	return cascade, cmm.NewEmptyErrorHandler()
}

// ReviveConditionService revive una condicion eliminada: vuelve a inactiva como recien creada. La de cronjob se evalua
// en el siguiente ciclo; la de webhook queda sin vencimiento hasta la siguiente llamada del hook. Libera el lock por si
// la eliminaron mientras el cronjob la evaluaba. Sus triggers siguen eliminados hasta que se revivan
func ReviveConditionService(condition models.ConditionsModelType, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	var nextExecutionAt *time.Time
	if !condition.IsWebhookOnly {
		nextExecutionAt = &now
	}

	filter := bson.M{"_id": condition.ID, "tag_status": cmm.GenericStatusDead.Tag, "logical_delete": false}
	update := bson.M{
		"$set": bson.M{
			"id_status":         cmm.GenericStatusInactive.ID,
			"tag_status":        cmm.GenericStatusInactive.Tag,
			"status":            cmm.GenericStatusInactive.Name,
			"next_execution_at": nextExecutionAt,
			"failed_attempts":   0,
			"is_processing":     false,
			"last_updated_at":   now,
		},
	}

	result, err := models.ConditionsModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error reviviendo la condicion.", cmm.LevelDatabase, "SOPRE137")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("condition %s", condition.ID.Hex()), "La condicion ya no esta eliminada.", cmm.LevelError, "SOPRE138")
	}

	return cmm.NewEmptyErrorHandler()
}

// ReviveTriggerService revive un trigger eliminado: vuelve a activo y el hook lo dispara de nuevo
func ReviveTriggerService(idTrigger primitive.ObjectID, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": idTrigger, "tag_status": cmm.GenericStatusDead.Tag, "logical_delete": false}
	update := bson.M{
		"$set": bson.M{
			"id_status":       cmm.GenericStatusActive.ID,
			"tag_status":      cmm.GenericStatusActive.Tag,
			"status":          cmm.GenericStatusActive.Name,
			"last_updated_at": now,
		},
	}

	result, err := models.TriggersModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error reviviendo el trigger.", cmm.LevelDatabase, "SOPRE139")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("trigger %s", idTrigger.Hex()), "El trigger ya no esta eliminado.", cmm.LevelError, "SOPRE140")
	}

	return cmm.NewEmptyErrorHandler()
}

// ---------- Portfolio y transacciones ----------

// Margen para comparar cantidades en float64: una venta puede superar por redondeo la cantidad disponible
const portfolioQuantityEpsilon = 1e-9

// BuildPortfolioAssetPositionService reconstruye la posicion de un asset con sus transacciones (todas del mismo asset)
// en orden de ejecucion, con el metodo de costo promedio:
//   - Compra: suma la cantidad y el costo (value + fee); el costo promedio es costBasis / quantity
//   - Venta: no puede superar la cantidad disponible en ese momento; saca el costo promedio de lo vendido y suma a la
//     ganancia realizada lo recibido (value - fee) menos ese costo
//   - Dividendo: suma a la ganancia realizada value - fee
//
// Retorna false si no hay transacciones, el asset sale del portfolio
func BuildPortfolioAssetPositionService(transactions []models.PortfolioTransactionsModelType) (models.PortfolioAsset, bool, *cmm.ErrorHandler) {
	var position models.PortfolioAsset
	if len(transactions) == 0 {
		return position, false, cmm.NewEmptyErrorHandler()
	}

	ordered := slices.Clone(transactions)
	slices.SortStableFunc(ordered, func(a, b models.PortfolioTransactionsModelType) int {
		if byExecution := a.ExecutedAt.Compare(b.ExecutedAt); byExecution != 0 {
			return byExecution
		}
		if byCreation := a.CreatedDate.Compare(b.CreatedDate); byCreation != 0 {
			return byCreation
		}
		return strings.Compare(a.ID.Hex(), b.ID.Hex())
	})

	for _, transaction := range ordered {
		switch transaction.TagTypeTransaction {
		case cmm.TransactionTypeBuy.Tag:
			position.Quantity += transaction.Quantity
			position.CostBasis += transaction.Value + transaction.Fee
			position.AverageCost = position.CostBasis / position.Quantity
		case cmm.TransactionTypeSell.Tag:
			if transaction.Quantity > position.Quantity+portfolioQuantityEpsilon {
				return position, false, cmm.NewErrorHandler(fmt.Errorf("sell %s quantity %v available %v", transaction.ID.Hex(), transaction.Quantity, position.Quantity),
					fmt.Sprintf("La venta del %s de %v %s supera la cantidad disponible en ese momento (%v)", transaction.ExecutedAt.Format(time.RFC3339), transaction.Quantity, transaction.TagAsset, position.Quantity),
					cmm.LevelError, "SOPRE073")
			}
			soldCost := position.AverageCost * transaction.Quantity
			position.RealizedPnL += transaction.Value - transaction.Fee - soldCost
			position.Quantity -= transaction.Quantity
			position.CostBasis -= soldCost
			if position.Quantity <= portfolioQuantityEpsilon {
				position.Quantity = 0
				position.CostBasis = 0
				position.AverageCost = 0
			}
		case cmm.TransactionTypeDividend.Tag:
			position.RealizedPnL += transaction.Value - transaction.Fee
		default:
			return position, false, cmm.NewErrorHandler(fmt.Errorf("transaction %s tag %s", transaction.ID.Hex(), transaction.TagTypeTransaction),
				"La transaccion no mueve la posicion de un asset: "+transaction.TagTypeTransaction, cmm.LevelError, "SOPRE074")
		}
	}

	// Los datos del asset se toman de la transaccion mas reciente
	last := ordered[len(ordered)-1]
	if last.IDAsset != nil {
		position.IDAsset = *last.IDAsset
	}
	if last.IDTypeAsset != nil {
		position.IDTypeAsset = *last.IDTypeAsset
	}
	position.TypeTagAsset = last.TypeTagAsset
	position.TypeNameAsset = last.TypeNameAsset
	position.TypeDescriptionAsset = last.TypeDescriptionAsset
	position.TagAsset = last.TagAsset
	position.NameAsset = last.NameAsset
	position.DescriptionAsset = last.DescriptionAsset

	return position, true, cmm.NewEmptyErrorHandler()
}

// SetPortfolioAssetPositionService reemplaza la posicion del asset en la cartera, la agrega al final si no estaba o la
// quita si position es nil. No modifica la cartera recibida y nunca retorna nil
func SetPortfolioAssetPositionService(assets []models.PortfolioAsset, idAsset primitive.ObjectID, position *models.PortfolioAsset) []models.PortfolioAsset {
	result := make([]models.PortfolioAsset, 0, len(assets)+1)
	found := false

	for _, asset := range assets {
		if asset.IDAsset != idAsset {
			result = append(result, asset)
			continue
		}
		found = true
		if position != nil {
			result = append(result, *position)
		}
	}

	if !found && position != nil {
		result = append(result, *position)
	}

	return result
}

// refreshPortfolioAssetsService reconstruye dentro de la transaccion de MongoDB la posicion de los assets en el
// portfolio con sus transacciones no borradas. Si una venta supera la cantidad disponible retorna el error y la
// transaccion se revierte
func refreshPortfolioAssetsService(sessCtx mongo.SessionContext, idPortfolio primitive.ObjectID, idAssets []primitive.ObjectID, now time.Time) *cmm.ErrorHandler {
	var portfolio models.PortfolioModelType
	errFind := models.PortfolioModel.FindOne(sessCtx, bson.M{"_id": idPortfolio, "logical_delete": false}).Decode(&portfolio)
	if errFind != nil {
		return cmm.NewErrorHandler(errFind, "Error consultando el portfolio de la transaccion.", cmm.LevelDatabase, "SOPRE075")
	}

	assets := portfolio.Assets
	for _, idAsset := range idAssets {
		transactions := make([]models.PortfolioTransactionsModelType, 0)
		filter := bson.M{"id_portfolio": idPortfolio, "id_asset": idAsset, "logical_delete": false}
		cursor, errQuery := models.PortfolioTransactionsModel.Find(sessCtx, filter)
		if errQuery != nil {
			return cmm.NewErrorHandler(errQuery, "Error consultando las transacciones del asset.", cmm.LevelDatabase, "SOPRE076")
		}
		errDecode := cursor.All(sessCtx, &transactions)
		if errDecode != nil {
			return cmm.NewErrorHandler(errDecode, "Error decodificando las transacciones del asset.", cmm.LevelDatabase, "SOPRE077")
		}

		position, exists, err := BuildPortfolioAssetPositionService(transactions)
		if !err.IsEmtpy() {
			return err
		}

		if exists {
			assets = SetPortfolioAssetPositionService(assets, idAsset, &position)
		} else {
			assets = SetPortfolioAssetPositionService(assets, idAsset, nil)
		}
	}

	update := bson.M{"$set": bson.M{"assets": assets, "last_updated_at": now}}
	_, errUpdate := models.PortfolioModel.UpdateOne(sessCtx, bson.M{"_id": idPortfolio}, update)
	if errUpdate != nil {
		return cmm.NewErrorHandler(errUpdate, "Error actualizando la cartera del portfolio.", cmm.LevelDatabase, "SOPRE078")
	}

	return cmm.NewEmptyErrorHandler()
}

// CreatePortfolioService inserta un portfolio vacio
func CreatePortfolioService(portfolio models.PortfolioModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	result, err := models.PortfolioModel.InsertOne(ctx, portfolio)
	if err != nil {
		return "", cmm.NewErrorHandler(err, "Error creando el portfolio.", cmm.LevelDatabase, "SOPRE079")
	}

	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE080")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// UpdatePortfolioService cambia el tag, nombre y descripcion de un portfolio del usuario. La cartera no se toca
func UpdatePortfolioService(idPortfolio primitive.ObjectID, idUser primitive.ObjectID, tag, name, description string, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": idPortfolio, "id_user": idUser, "logical_delete": false}
	update := bson.M{"$set": bson.M{"tag": tag, "name": name, "description": description, "last_updated_at": now}}

	result, err := models.PortfolioModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error actualizando el portfolio.", cmm.LevelDatabase, "SOPRE081")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("portfolio %s", idPortfolio.Hex()), "El portfolio no existe o fue borrado.", cmm.LevelError, "SOPRE082")
	}

	return cmm.NewEmptyErrorHandler()
}

// DeletePortfolioService borra logicamente el portfolio del usuario y todas sus transacciones en una transaccion
func DeletePortfolioService(idPortfolio primitive.ObjectID, idUser primitive.ObjectID, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE083")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		deleteSet := bson.M{"$set": bson.M{"logical_delete": true, "last_updated_at": now}}

		portfolioFilter := bson.M{"_id": idPortfolio, "id_user": idUser, "logical_delete": false}
		result, errPortfolio := models.PortfolioModel.UpdateOne(sessCtx, portfolioFilter, deleteSet)
		if errPortfolio != nil {
			return nil, cmm.NewErrorHandler(errPortfolio, "Error borrando el portfolio.", cmm.LevelDatabase, "SOPRE084")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("portfolio %s", idPortfolio.Hex()), "El portfolio no existe o ya fue borrado.", cmm.LevelError, "SOPRE085")
		}

		transactionsFilter := bson.M{"id_portfolio": idPortfolio, "logical_delete": false}
		if _, errTransactions := models.PortfolioTransactionsModel.UpdateMany(sessCtx, transactionsFilter, deleteSet); errTransactions != nil {
			return nil, cmm.NewErrorHandler(errTransactions, "Error borrando las transacciones del portfolio.", cmm.LevelDatabase, "SOPRE086")
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Error en la transaccion del borrado del portfolio.", cmm.LevelDatabase, "SOPRE087")
	}

	return cmm.NewEmptyErrorHandler()
}

// CreatePortfolioTransactionService inserta la transaccion y, si tiene asset, reconstruye su posicion en el portfolio.
// Todo va en una transaccion: si la posicion queda invalida (venta mayor a lo disponible) no se inserta nada
func CreatePortfolioTransactionService(transaction models.PortfolioTransactionsModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return "", cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE088")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		if _, errInsert := models.PortfolioTransactionsModel.InsertOne(sessCtx, transaction); errInsert != nil {
			return nil, cmm.NewErrorHandler(errInsert, "Error creando la transaccion del portfolio.", cmm.LevelDatabase, "SOPRE089")
		}

		// Depositos y retiros no tienen asset: no mueven la cartera
		if transaction.IDAsset == nil {
			return nil, nil
		}

		errRefresh := refreshPortfolioAssetsService(sessCtx, transaction.IDPortfolio, []primitive.ObjectID{*transaction.IDAsset}, transaction.LastUpdatedAt)
		if !errRefresh.IsEmtpy() {
			return nil, errRefresh
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return "", handler
		}
		return "", cmm.NewErrorHandler(err, "Error en la transaccion de la creacion de la transaccion del portfolio.", cmm.LevelDatabase, "SOPRE090")
	}

	return transaction.ID.Hex(), cmm.NewEmptyErrorHandler()
}

// ReplacePortfolioTransactionService reemplaza la transaccion (mismo id) y reconstruye la posicion del asset anterior y
// del nuevo si cambio. Si alguna posicion queda invalida no se guarda nada
func ReplacePortfolioTransactionService(previous models.PortfolioTransactionsModelType, updated models.PortfolioTransactionsModelType) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	idAssets := make([]primitive.ObjectID, 0, 2)
	if previous.IDAsset != nil {
		idAssets = append(idAssets, *previous.IDAsset)
	}
	if updated.IDAsset != nil && !slices.Contains(idAssets, *updated.IDAsset) {
		idAssets = append(idAssets, *updated.IDAsset)
	}

	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE091")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		filter := bson.M{"_id": previous.ID, "logical_delete": false}
		result, errReplace := models.PortfolioTransactionsModel.ReplaceOne(sessCtx, filter, updated)
		if errReplace != nil {
			return nil, cmm.NewErrorHandler(errReplace, "Error actualizando la transaccion del portfolio.", cmm.LevelDatabase, "SOPRE092")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("transaction %s", previous.ID.Hex()), "La transaccion no existe o fue borrada.", cmm.LevelError, "SOPRE093")
		}

		if len(idAssets) == 0 {
			return nil, nil
		}

		errRefresh := refreshPortfolioAssetsService(sessCtx, updated.IDPortfolio, idAssets, updated.LastUpdatedAt)
		if !errRefresh.IsEmtpy() {
			return nil, errRefresh
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Error en la transaccion de la actualizacion de la transaccion del portfolio.", cmm.LevelDatabase, "SOPRE094")
	}

	return cmm.NewEmptyErrorHandler()
}

// DeletePortfolioTransactionService borra logicamente la transaccion y reconstruye la posicion de su asset. Si al
// quitarla una venta posterior supera la cantidad disponible no se borra
func DeletePortfolioTransactionService(transaction models.PortfolioTransactionsModelType, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE095")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		filter := bson.M{"_id": transaction.ID, "logical_delete": false}
		update := bson.M{"$set": bson.M{"logical_delete": true, "last_updated_at": now}}
		result, errDelete := models.PortfolioTransactionsModel.UpdateOne(sessCtx, filter, update)
		if errDelete != nil {
			return nil, cmm.NewErrorHandler(errDelete, "Error borrando la transaccion del portfolio.", cmm.LevelDatabase, "SOPRE096")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("transaction %s", transaction.ID.Hex()), "La transaccion no existe o ya fue borrada.", cmm.LevelError, "SOPRE097")
		}

		if transaction.IDAsset == nil {
			return nil, nil
		}

		errRefresh := refreshPortfolioAssetsService(sessCtx, transaction.IDPortfolio, []primitive.ObjectID{*transaction.IDAsset}, now)
		if !errRefresh.IsEmtpy() {
			return nil, errRefresh
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Error en la transaccion del borrado de la transaccion del portfolio.", cmm.LevelDatabase, "SOPRE098")
	}

	return cmm.NewEmptyErrorHandler()
}

// InsertConditionEvaluationsService inserta las evaluaciones de un lote de condiciones. Recibe el contexto de la
// transaccion del lote para que el historico se guarde junto con los cambios de status o no se guarde
func InsertConditionEvaluationsService(ctx context.Context, evaluations []models.ConditionEvaluationsModelType) *cmm.ErrorHandler {
	if len(evaluations) == 0 {
		return cmm.NewEmptyErrorHandler()
	}

	documents := make([]interface{}, len(evaluations))
	for i, evaluation := range evaluations {
		documents[i] = evaluation
	}

	// Unordered es mas rapido ya que las evaluaciones son independientes
	if _, err := models.ConditionEvaluationsModel.InsertMany(ctx, documents, options.InsertMany().SetOrdered(false)); err != nil {
		return cmm.NewErrorHandler(err, "Error insertando las evaluaciones de las condiciones.", cmm.LevelDatabase, "SOPRE099")
	}

	return cmm.NewEmptyErrorHandler()
}

// ---------- Backtesting ----------

// Nombre valido del archivo de un dataset: el SHA-256 del contenido en hexadecimal
var backtestFileSha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SaveBacktestDatasetFileService guarda el CSV de un dataset con su SHA-256 como nombre y retorna el hash. Los archivos
// nunca se reemplazan ni se borran: si el mismo contenido ya existe no se vuelve a escribir, y un dataset que cambia de
// archivo deja el anterior para repetir las corridas viejas. Se escribe en un temporal y se renombra para que una
// lectura concurrente nunca vea un archivo a medias
func SaveBacktestDatasetFileService(content []byte) (string, *cmm.ErrorHandler) {
	sum := sha256.Sum256(content)
	fileSha256 := hex.EncodeToString(sum[:])

	dir := backtestDir()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", cmm.NewErrorHandler(err, "Error creando la carpeta de backtests", cmm.LevelFatal, "SOPRE100")
	}

	path := backtestFilePath(fileSha256)
	if _, err := os.Stat(path); err == nil {
		return fileSha256, cmm.NewEmptyErrorHandler()
	}

	tmp, err := os.CreateTemp(dir, fileSha256+"-*.tmp")
	if err != nil {
		return "", cmm.NewErrorHandler(err, "Error creando el archivo temporal", cmm.LevelFatal, "SOPRE101")
	}
	defer os.Remove(tmp.Name())

	_, writeErr := tmp.Write(content)
	closeErr := tmp.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", cmm.NewErrorHandler(err, "Error escribiendo el archivo temporal", cmm.LevelFatal, "SOPRE102")
	}

	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", cmm.NewErrorHandler(err, "Error guardando el CSV del dataset", cmm.LevelFatal, "SOPRE103")
	}

	return fileSha256, cmm.NewEmptyErrorHandler()
}

// ReadBacktestDatasetFileService lee el CSV guardado con ese SHA-256 y valida que el contenido no haya cambiado
func ReadBacktestDatasetFileService(fileSha256 string) ([]byte, *cmm.ErrorHandler) {
	if !backtestFileSha256Pattern.MatchString(fileSha256) {
		return nil, cmm.NewErrorHandler(fmt.Errorf("sha256 %q", fileSha256), "El SHA-256 del dataset no es valido", cmm.LevelError, "SOPRE104")
	}

	content, err := os.ReadFile(backtestFilePath(fileSha256))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, cmm.NewErrorHandler(err, "El CSV del dataset no existe en la carpeta de backtests", cmm.LevelError, "SOPRE105")
	}
	if err != nil {
		return nil, cmm.NewErrorHandler(err, "Error leyendo el CSV del dataset", cmm.LevelFatal, "SOPRE106")
	}

	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != fileSha256 {
		return nil, cmm.NewErrorHandler(fmt.Errorf("sha256 %s", fileSha256), "El CSV del dataset cambio en disco", cmm.LevelFatal, "SOPRE107")
	}

	return content, cmm.NewEmptyErrorHandler()
}

// UpsertBacktestDatasetService guarda el dataset del asset y la temporalidad: si ya existe uno no borrado le cambia el
// archivo y el usuario que lo subio (conserva su id), si no lo crea. Retorna el id del dataset
func UpsertBacktestDatasetService(dataset models.BacktestDatasetsModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"id_asset": dataset.IDAsset, "id_candlestick_timeframe": dataset.IDCandlestickTimeframe, "logical_delete": false}
	update := bson.M{
		"$set": bson.M{
			"tag_asset":                  dataset.TagAsset,
			"asset":                      dataset.Asset,
			"tag_candlestick_timeframe":  dataset.TagCandlestickTimeframe,
			"candlestick_timeframe":      dataset.CandlestickTimeframe,
			"file_sha256":                dataset.FileSha256,
			"original_name":              dataset.OriginalName,
			"size_bytes":                 dataset.SizeBytes,
			"row_count":                  dataset.RowCount,
			"first_bar_at":               dataset.FirstBarAt,
			"last_bar_at":                dataset.LastBarAt,
			"allow_session_gaps":         dataset.AllowSessionGaps,
			"gaps":                       dataset.Gaps,
			"id_user":                    dataset.IDUser,
			"id_type_privilege":          dataset.IDTypePrivilege,
			"tag_type_privilege":         dataset.TagTypePrivilege,
			"name_type_privilege":        dataset.NameTypePrivilege,
			"description_type_privilege": dataset.DescriptionTypePrivilege,
			"last_updated_at":            dataset.LastUpdatedAt,
		},
		"$setOnInsert": bson.M{
			"_id":          dataset.ID,
			"created_date": dataset.CreatedDate,
			"core_db":      dataset.CoreDB,
			"core_version": dataset.CoreVersion,
			"user_db":      dataset.UserDB,
			"schema_db":    dataset.SchemaDB,
		},
	}
	opts := options.FindOneAndUpdate().
		SetUpsert(true).
		SetReturnDocument(options.After).
		SetProjection(bson.M{"_id": 1})

	var saved models.BacktestDatasetsModelType
	if err := models.BacktestDatasetsModel.FindOneAndUpdate(ctx, filter, update, opts).Decode(&saved); err != nil {
		return "", cmm.NewErrorHandler(err, "Error guardando el dataset", cmm.LevelDatabase, "SOPRE108")
	}

	return saved.ID.Hex(), cmm.NewEmptyErrorHandler()
}

// CreateBacktestRunsService inserta las corridas en cola y retorna sus ids en el mismo orden
func CreateBacktestRunsService(runs []models.BacktestRunsModelType) ([]string, *cmm.ErrorHandler) {
	ids := make([]string, 0, len(runs))
	if len(runs) == 0 {
		return ids, cmm.NewEmptyErrorHandler()
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	documents := make([]interface{}, len(runs))
	for i, run := range runs {
		documents[i] = run
	}

	if _, err := models.BacktestRunsModel.InsertMany(ctx, documents); err != nil {
		return ids, cmm.NewErrorHandler(err, "Error encolando las corridas de backtest", cmm.LevelDatabase, "SOPRE109")
	}

	for _, run := range runs {
		ids = append(ids, run.ID.Hex())
	}
	return ids, cmm.NewEmptyErrorHandler()
}

// QueueAgentTriggerBacktestService encola la corrida del trigger que acaba de crear un agente sobre el dataset de su
// asset y temporalidad, con los costos de models.AgentBacktestSettings. Retorna el id de la corrida, "" si no hay
// dataset o el trigger no se puede simular (se encolara al subir el dataset)
func QueueAgentTriggerBacktestService(trigger models.TriggersModelType, owner models.RecordOwnerData) (string, *cmm.ErrorHandler) {
	dataset, err := GetBacktestDatasetByAssetTimeframeService(trigger.IDAsset, trigger.IDCandlestickTimeframe)
	if !err.IsEmtpy() {
		return "", err
	}
	if dataset.ID.IsZero() {
		return "", cmm.NewEmptyErrorHandler()
	}

	problems := models.BacktestTriggerProblems(trigger, dataset)
	if len(problems) > 0 {
		log.Printf("[BACKTEST] El trigger %s no se encola: %s", trigger.Tag, strings.Join(problems, "; "))
		return "", cmm.NewEmptyErrorHandler()
	}

	run, err := models.NewBacktestRunModel(dataset, trigger, PineCodeSha256Service(trigger.PineCode), models.AgentBacktestSettings(), owner)
	if !err.IsEmtpy() {
		return "", err
	}

	idRuns, err := CreateBacktestRunsService([]models.BacktestRunsModelType{run})
	if !err.IsEmtpy() {
		return "", err
	}
	return idRuns[0], cmm.NewEmptyErrorHandler()
}

// QueuePendingAgentBacktestsService encola, sobre el archivo actual del dataset, las corridas de los triggers de los
// agentes que esperan al Financial Judge con su asset y temporalidad y que no tienen una corrida que sirva
// (GetTriggersAwaitingBacktestService). Retorna los ids de las corridas encoladas
func QueuePendingAgentBacktestsService(idDataset primitive.ObjectID, owner models.RecordOwnerData) ([]string, *cmm.ErrorHandler) {
	dataset, err := GetBacktestDatasetService(idDataset)
	if !err.IsEmtpy() {
		return []string{}, err
	}
	if dataset.ID.IsZero() {
		return []string{}, cmm.NewErrorHandler(fmt.Errorf("dataset %s", idDataset.Hex()), "El dataset no existe", cmm.LevelError, "SOPRE150")
	}

	triggers, err := GetTriggersAwaitingBacktestService(dataset)
	if !err.IsEmtpy() {
		return []string{}, err
	}

	runs := make([]models.BacktestRunsModelType, 0, len(triggers))
	for _, trigger := range triggers {
		problems := models.BacktestTriggerProblems(trigger, dataset)
		if len(problems) > 0 {
			log.Printf("[BACKTEST] El trigger %s no se encola: %s", trigger.Tag, strings.Join(problems, "; "))
			continue
		}

		run, err := models.NewBacktestRunModel(dataset, trigger, PineCodeSha256Service(trigger.PineCode), models.AgentBacktestSettings(), owner)
		if !err.IsEmtpy() {
			return []string{}, err
		}
		runs = append(runs, run)
	}

	return CreateBacktestRunsService(runs)
}

// FailStaleBacktestRunsService marca fallidas las corridas en ejecucion por mas de BacktestRunClaimTimeout: el binario
// se cayo sin cerrarlas. Guarda en la corrida el tracking code SOPRE110. Retorna cuantas marco
func FailStaleBacktestRunsService(now time.Time) (int64, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// No se usa NewErrorHandler porque registra el error en el log en cada ejecucion aunque no haya corridas abandonadas
	staleMessage := fmt.Sprintf("La corrida estuvo en ejecucion mas de %s sin terminar, el backtester se detuvo", cmm.BacktestRunClaimTimeout)
	staleTrackingCode := "SOPRE110"
	filter := bson.M{
		"logical_delete": false,
		"tag_status":     cmm.BacktestRunStatusRunning.Tag,
		"started_at":     bson.M{"$lt": now.Add(-cmm.BacktestRunClaimTimeout)},
	}
	update := bson.M{"$set": bson.M{
		"id_status":           cmm.BacktestRunStatusFailed.ID,
		"tag_status":          cmm.BacktestRunStatusFailed.Tag,
		"status":              cmm.BacktestRunStatusFailed.Name,
		"error":               staleMessage,
		"error_tracking_code": staleTrackingCode,
		"finished_at":         now,
		"last_updated_at":     now,
	}}

	result, err := models.BacktestRunsModel.UpdateMany(ctx, filter, update)
	if err != nil {
		return 0, cmm.NewErrorHandler(err, "Error marcando las corridas de backtest abandonadas", cmm.LevelDatabase, "SOPRE111")
	}

	return result.ModifiedCount, cmm.NewEmptyErrorHandler()
}

// ClaimBacktestRunService toma la corrida en cola mas antigua y la pasa a ejecucion con un FindOneAndUpdate atomico,
// asi dos ejecuciones del binario no procesan la misma. Si no hay ninguna retorna la corrida vacia sin error
func ClaimBacktestRunService(now time.Time) (models.BacktestRunsModelType, *cmm.ErrorHandler) {
	var run models.BacktestRunsModelType

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"logical_delete": false, "tag_status": cmm.BacktestRunStatusQueued.Tag}
	update := bson.M{"$set": bson.M{
		"id_status":       cmm.BacktestRunStatusRunning.ID,
		"tag_status":      cmm.BacktestRunStatusRunning.Tag,
		"status":          cmm.BacktestRunStatusRunning.Name,
		"started_at":      now,
		"last_updated_at": now,
	}}
	opts := options.FindOneAndUpdate().
		SetSort(bson.D{{Key: "created_date", Value: 1}, {Key: "_id", Value: 1}}).
		SetReturnDocument(options.After)

	err := models.BacktestRunsModel.FindOneAndUpdate(ctx, filter, update, opts).Decode(&run)
	if err == mongo.ErrNoDocuments {
		return models.BacktestRunsModelType{}, cmm.NewEmptyErrorHandler()
	}
	if err != nil {
		return models.BacktestRunsModelType{}, cmm.NewErrorHandler(err, "Error tomando la corrida de backtest de la cola", cmm.LevelDatabase, "SOPRE112")
	}

	return run, cmm.NewEmptyErrorHandler()
}

// BacktestRunFinish resultado con el que se cierra una corrida de backtest. Results es nil y Error tiene la razon si fallo
type BacktestRunFinish struct {
	IDRun             primitive.ObjectID
	Status            cmm.CatalogStatus
	Conditions        []models.BacktestRunCondition
	Results           *models.BacktestResults
	Trades            []models.BacktestTrade
	Error             *string
	ErrorTrackingCode *string
}

// FinishBacktestRunService cierra la corrida si sigue en ejecucion. Si ya no lo esta (se marco abandonada) retorna error
func FinishBacktestRunService(finish BacktestRunFinish, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	conditions := finish.Conditions
	if conditions == nil {
		conditions = []models.BacktestRunCondition{}
	}
	trades := finish.Trades
	if trades == nil {
		trades = []models.BacktestTrade{}
	}

	filter := bson.M{"_id": finish.IDRun, "tag_status": cmm.BacktestRunStatusRunning.Tag}
	update := bson.M{"$set": bson.M{
		"id_status":           finish.Status.ID,
		"tag_status":          finish.Status.Tag,
		"status":              finish.Status.Name,
		"conditions":          conditions,
		"results":             finish.Results,
		"trades":              trades,
		"error":               finish.Error,
		"error_tracking_code": finish.ErrorTrackingCode,
		"finished_at":         now,
		"last_updated_at":     now,
	}}

	result, err := models.BacktestRunsModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error cerrando la corrida de backtest", cmm.LevelDatabase, "SOPRE113")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("run %s", finish.IDRun.Hex()), "La corrida de backtest ya no esta en ejecucion", cmm.LevelError, "SOPRE114")
	}

	return cmm.NewEmptyErrorHandler()
}

// backtestDir carpeta donde se guardan los CSV de los datasets
func backtestDir() string {
	if dir := os.Getenv(cmm.BacktestDirEnv); dir != "" {
		return dir
	}
	return cmm.BacktestDefaultDir
}

// backtestFilePath ruta del CSV de un dataset. El nombre sale del hash, nunca del nombre subido
func backtestFilePath(fileSha256 string) string {
	return filepath.Join(backtestDir(), fileSha256+".csv")
}

// PineCodeSha256Service SHA-256 en hexadecimal del pine_code del trigger, nil si no tiene. Se guarda en la corrida de
// backtest para saber con que version del codigo se exportaron las señales
func PineCodeSha256Service(pineCode *string) *string {
	if pineCode == nil {
		return nil
	}

	sum := sha256.Sum256([]byte(*pineCode))
	hash := hex.EncodeToString(sum[:])
	return &hash
}

// ---------- Hook de condiciones ----------

// WebhookConditionUpdate datos que guarda el hook de condiciones sobre una condicion is_webhook_only
type WebhookConditionUpdate struct {
	IDCondition primitive.ObjectID
	NewStatus   *cmm.CatalogStatus // nil si el status no cambia
	Metadata    map[string]any     // nil si el hook no envio metadata, asi se conserva la anterior
	Evaluation  models.ConditionEvaluationsModelType
	ExecutedAt  time.Time
	ExpiresAt   *time.Time // Vencimiento del status activo (next_execution_at), nil si la condicion no vence
}

// WebhookConditionExpiresAtService retorna cuando vence el status de la condicion is_webhook_only si el hook no lo vuelve
// a confirmar: executedAt + interval_seconds. Sin interval_seconds (o <= 0) la condicion no vence y retorna nil
func WebhookConditionExpiresAtService(condition models.ConditionsModelType, executedAt time.Time) *time.Time {
	if condition.IntervalSeconds == nil || *condition.IntervalSeconds <= 0 {
		return nil
	}

	expiresAt := executedAt.Add(time.Duration(*condition.IntervalSeconds) * time.Second)
	return &expiresAt
}

// NewWebhookConditionStatusService retorna el status (activo o inactivo) que corresponde al tagStatus del hook o nil si
// la condicion ya lo tiene. Retorna error si el tagStatus no es activo ni inactivo
func NewWebhookConditionStatusService(condition models.ConditionsModelType, tagStatus string) (*cmm.CatalogStatus, *cmm.ErrorHandler) {
	var target cmm.CatalogStatus
	switch tagStatus {
	case cmm.GenericStatusActive.Tag:
		target = cmm.GenericStatusActive
	case cmm.GenericStatusInactive.Tag:
		target = cmm.GenericStatusInactive
	default:
		return nil, cmm.NewErrorHandler(fmt.Errorf("tag_status %q", tagStatus), "El status de la condicion solo puede ser activo o inactivo", cmm.LevelError, "SOPRE115")
	}

	if condition.TagStatus == target.Tag {
		return nil, cmm.NewEmptyErrorHandler()
	}

	return &target, cmm.NewEmptyErrorHandler()
}

// SaveWebhookConditionService guarda en una transaccion el status y la metadata de la condicion is_webhook_only, replica el
// status en las oportunidades en curso y guarda la evaluacion (historico). Cada llamada es un heartbeat: actualiza
// last_executed_at y el vencimiento (next_execution_at) aunque el status no cambie. Las oportunidades se activan en el
// siguiente ciclo del cronjob
func SaveWebhookConditionService(update WebhookConditionUpdate) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE116")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())

	// El callback del driver debe retornar error nil para hacer COMMIT, cualquier otro valor hace ROLLBACK
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// A. Actualizamos la condicion. El filtro de status evita pisar una condicion que paso a pendiente o no aprobada
		filter := bson.M{
			"_id":             update.IDCondition,
			"is_webhook_only": true,
			"logical_delete":  false,
			"tag_status":      bson.M{"$in": []string{cmm.GenericStatusActive.Tag, cmm.GenericStatusInactive.Tag}},
		}
		set := bson.M{
			"last_executed_at":  update.ExecutedAt,
			"next_execution_at": update.ExpiresAt,
			"last_updated_at":   time.Now().UTC(),
		}
		if update.NewStatus != nil {
			set["id_status"] = update.NewStatus.ID
			set["tag_status"] = update.NewStatus.Tag
			set["status"] = update.NewStatus.Name
		}
		if update.Metadata != nil {
			set["metadata"] = update.Metadata
		}

		result, errUpdate := models.ConditionsModel.UpdateOne(sessCtx, filter, bson.M{"$set": set})
		if errUpdate != nil {
			return nil, cmm.NewErrorHandler(errUpdate, "Error actualizando la condicion del hook.", cmm.LevelDatabase, "SOPRE117")
		}
		if result.MatchedCount == 0 {
			return nil, cmm.NewErrorHandler(fmt.Errorf("condition %s", update.IDCondition.Hex()), "La condicion ya no puede actualizarse por hook.", cmm.LevelError, "SOPRE118")
		}

		// B. Replicamos el status en las oportunidades en curso solo si cambio
		if update.NewStatus != nil {
			changes := []ConditionStatusChange{{IDCondition: update.IDCondition, NewStatus: *update.NewStatus}}
			if errOpp := UpdateOpportunitiesConditionsStatusService(sessCtx, changes); !errOpp.IsEmtpy() {
				return nil, errOpp
			}
		}

		// C. Guardamos la evaluacion, tambien si el status no cambio
		evaluations := []models.ConditionEvaluationsModelType{update.Evaluation}
		if errEval := InsertConditionEvaluationsService(sessCtx, evaluations); !errEval.IsEmtpy() {
			return nil, errEval
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		// Si el error es nuestro conservamos su tracking code
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return handler
		}
		return cmm.NewErrorHandler(err, "Transaccion abortada guardando la condicion del hook.", cmm.LevelDatabase, "SOPRE119")
	}

	return cmm.NewEmptyErrorHandler()
}

// WebhookConditionExpiration condicion is_webhook_only vencida y la evaluacion (fallida) que deja en el historico
type WebhookConditionExpiration struct {
	IDCondition primitive.ObjectID
	Evaluation  models.ConditionEvaluationsModelType
}

// ExpireWebhookConditionsService pasa a inactivas, en una transaccion, las condiciones is_webhook_only cuyo status activo
// vencio, replica el status en las oportunidades en curso y guarda sus evaluaciones. Cada condicion se vuelve a filtrar
// por activa y vencida, asi una que el hook renovo despues de listarla no se toca. Retorna cuantas se vencieron
func ExpireWebhookConditionsService(expirations []WebhookConditionExpiration, now time.Time) (int, *cmm.ErrorHandler) {
	if len(expirations) == 0 {
		return 0, cmm.NewEmptyErrorHandler()
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return 0, cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE120")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	inactive := cmm.GenericStatusInactive
	expired := 0

	// El callback del driver debe retornar error nil para hacer COMMIT, cualquier otro valor hace ROLLBACK.
	// WithTransaction puede reintentar el callback, por eso los contadores y listas se reinician dentro
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		expired = 0
		changes := make([]ConditionStatusChange, 0, len(expirations))
		evaluations := make([]models.ConditionEvaluationsModelType, 0, len(expirations))

		for _, expiration := range expirations {
			filter := bson.M{
				"_id":               expiration.IDCondition,
				"is_webhook_only":   true,
				"logical_delete":    false,
				"tag_status":        cmm.GenericStatusActive.Tag,
				"next_execution_at": bson.M{"$ne": nil, "$lt": now},
			}
			set := bson.M{
				"id_status":       inactive.ID,
				"tag_status":      inactive.Tag,
				"status":          inactive.Name,
				"last_updated_at": time.Now().UTC(),
			}

			result, errUpdate := models.ConditionsModel.UpdateOne(sessCtx, filter, bson.M{"$set": set})
			if errUpdate != nil {
				return nil, cmm.NewErrorHandler(errUpdate, "Error venciendo la condicion de webhook.", cmm.LevelDatabase, "SOPRE121")
			}
			if result.MatchedCount == 0 {
				continue
			}

			expired++
			changes = append(changes, ConditionStatusChange{IDCondition: expiration.IDCondition, NewStatus: inactive})
			evaluations = append(evaluations, expiration.Evaluation)
		}

		if errOpp := UpdateOpportunitiesConditionsStatusService(sessCtx, changes); !errOpp.IsEmtpy() {
			return nil, errOpp
		}

		if errEval := InsertConditionEvaluationsService(sessCtx, evaluations); !errEval.IsEmtpy() {
			return nil, errEval
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return 0, handler
		}
		return 0, cmm.NewErrorHandler(err, "Transaccion abortada venciendo las condiciones de webhook.", cmm.LevelDatabase, "SOPRE122")
	}

	return expired, cmm.NewEmptyErrorHandler()
}

// ---------- Agentes: instrucciones del super usuario y corridas a demanda ----------

// CreateAgentInstructionService inserta una instruccion pendiente para la empresa de agentes
func CreateAgentInstructionService(instruction models.AgentInstructionsModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	result, err := models.AgentInstructionsModel.InsertOne(ctx, instruction)
	if err != nil {
		return "", cmm.NewErrorHandler(err, err.Error(), cmm.LevelDatabase, "SOPRE157")
	}

	insertedID, ok := result.InsertedID.(primitive.ObjectID)
	if !ok {
		return "", cmm.NewErrorHandler(nil, "Error parseando el object ID.", cmm.LevelFatal, "SOPRE158")
	}

	return insertedID.Hex(), cmm.NewEmptyErrorHandler()
}

// DeleteAgentInstructionService borra logicamente una instruccion que sigue pendiente
func DeleteAgentInstructionService(idInstruction primitive.ObjectID, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": idInstruction, "tag_status": cmm.AgentInstructionStatusPending.Tag, "logical_delete": false}
	update := bson.M{"$set": bson.M{"logical_delete": true, "last_updated_at": now}}

	result, err := models.AgentInstructionsModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error borrando la instruccion.", cmm.LevelDatabase, "SOPRE159")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("instruction %s", idInstruction.Hex()), "La instruccion ya fue leida por la empresa o borrada.", cmm.LevelError, "SOPRE160")
	}

	return cmm.NewEmptyErrorHandler()
}

// ConsumeAgentInstructionsService marca como leidas por la corrida de la empresa las instrucciones que siguen
// pendientes. Las que ya se borraron o se consumieron no se tocan
func ConsumeAgentInstructionsService(idInstructions []primitive.ObjectID, idCompanyRun primitive.ObjectID, now time.Time) *cmm.ErrorHandler {
	if len(idInstructions) == 0 {
		return cmm.NewEmptyErrorHandler()
	}

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{
		"_id":            bson.M{"$in": idInstructions},
		"tag_status":     cmm.AgentInstructionStatusPending.Tag,
		"logical_delete": false,
	}
	update := bson.M{"$set": bson.M{
		"id_status":       cmm.AgentInstructionStatusConsumed.ID,
		"tag_status":      cmm.AgentInstructionStatusConsumed.Tag,
		"status":          cmm.AgentInstructionStatusConsumed.Name,
		"id_company_run":  idCompanyRun,
		"consumed_at":     now,
		"last_updated_at": now,
	}}

	if _, err := models.AgentInstructionsModel.UpdateMany(ctx, filter, update); err != nil {
		return cmm.NewErrorHandler(err, "Error marcando las instrucciones como leidas.", cmm.LevelDatabase, "SOPRE161")
	}

	return cmm.NewEmptyErrorHandler()
}

// CreateAgentRunRequestService inserta la corrida a demanda y, si se envio, su instruccion en una transaccion: si una
// falla no queda la otra
func CreateAgentRunRequestService(request models.AgentRunRequestsModelType, instruction *models.AgentInstructionsModelType) (string, *cmm.ErrorHandler) {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	// Usamos cmm.Database porque cmm.AppConfig puede ser nil al iniciar
	session, err := cmm.Database.Client().StartSession()
	if err != nil {
		return "", cmm.NewErrorHandler(err, "Error iniciando la sesion de MongoDB.", cmm.LevelDatabase, "SOPRE162")
	}
	defer session.EndSession(ctx)

	txnOpts := options.Transaction().SetWriteConcern(writeconcern.Majority())
	_, err = session.WithTransaction(ctx, func(sessCtx mongo.SessionContext) (interface{}, error) {
		// A. La instruccion enviada con el pedido
		if instruction != nil {
			if _, errInsert := models.AgentInstructionsModel.InsertOne(sessCtx, *instruction); errInsert != nil {
				return nil, cmm.NewErrorHandler(errInsert, "Error guardando la instruccion.", cmm.LevelDatabase, "SOPRE163")
			}
		}

		// B. El pedido de corrida
		if _, errInsert := models.AgentRunRequestsModel.InsertOne(sessCtx, request); errInsert != nil {
			return nil, cmm.NewErrorHandler(errInsert, "Error guardando la corrida a demanda.", cmm.LevelDatabase, "SOPRE164")
		}

		return nil, nil
	}, txnOpts)
	if err != nil {
		var handler *cmm.ErrorHandler
		if errors.As(err, &handler) {
			return "", handler
		}
		return "", cmm.NewErrorHandler(err, "Error en la transaccion de la corrida a demanda.", cmm.LevelDatabase, "SOPRE165")
	}

	return request.ID.Hex(), cmm.NewEmptyErrorHandler()
}

// DeleteAgentRunRequestService borra logicamente una corrida a demanda que sigue pendiente. Su instruccion, si la
// tiene, sigue pendiente para la siguiente corrida de la empresa
func DeleteAgentRunRequestService(idRequest primitive.ObjectID, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": idRequest, "tag_status": cmm.AgentRequestStatusPending.Tag, "logical_delete": false}
	update := bson.M{"$set": bson.M{"logical_delete": true, "last_updated_at": now}}

	result, err := models.AgentRunRequestsModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error borrando la corrida a demanda.", cmm.LevelDatabase, "SOPRE166")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("request %s", idRequest.Hex()), "La corrida a demanda ya fue tomada por el runner o borrada.", cmm.LevelError, "SOPRE167")
	}

	return cmm.NewEmptyErrorHandler()
}

// ClaimAgentRunRequestService da por fallidas las corridas a demanda en ejecucion por mas de
// cmm.AgentRunRequestTimeout (el runner murio sin cerrarlas: no se repiten para no gastar de nuevo el plan de Claude)
// y toma la pendiente mas antigua con un FindOneAndUpdate atomico. found es false si no hay ninguna pendiente
func ClaimAgentRunRequestService(now time.Time) (models.AgentRunRequestsModelType, bool, *cmm.ErrorHandler) {
	var request models.AgentRunRequestsModelType

	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	staleFilter := bson.M{
		"tag_status":     cmm.AgentRequestStatusRunning.Tag,
		"started_at":     bson.M{"$lt": now.Add(-cmm.AgentRunRequestTimeout)},
		"logical_delete": false,
	}
	staleUpdate := bson.M{"$set": bson.M{
		"id_status":       cmm.AgentRequestStatusFailed.ID,
		"tag_status":      cmm.AgentRequestStatusFailed.Tag,
		"status":          cmm.AgentRequestStatusFailed.Name,
		"error":           "El runner no cerro la corrida a tiempo",
		"finished_at":     now,
		"last_updated_at": now,
	}}
	if _, err := models.AgentRunRequestsModel.UpdateMany(ctx, staleFilter, staleUpdate); err != nil {
		return request, false, cmm.NewErrorHandler(err, "Error cerrando las corridas a demanda abandonadas.", cmm.LevelDatabase, "SOPRE168")
	}

	filter := bson.M{"tag_status": cmm.AgentRequestStatusPending.Tag, "logical_delete": false}
	update := bson.M{"$set": bson.M{
		"id_status":       cmm.AgentRequestStatusRunning.ID,
		"tag_status":      cmm.AgentRequestStatusRunning.Tag,
		"status":          cmm.AgentRequestStatusRunning.Name,
		"started_at":      now,
		"last_updated_at": now,
	}}
	opts := options.FindOneAndUpdate().
		SetSort(bson.D{{Key: "created_date", Value: 1}, {Key: "_id", Value: 1}}).
		SetReturnDocument(options.After)

	err := models.AgentRunRequestsModel.FindOneAndUpdate(ctx, filter, update, opts).Decode(&request)
	if err == mongo.ErrNoDocuments {
		return request, false, cmm.NewEmptyErrorHandler()
	}
	if err != nil {
		return request, false, cmm.NewErrorHandler(err, "Error tomando la corrida a demanda.", cmm.LevelDatabase, "SOPRE169")
	}

	return request, true, cmm.NewEmptyErrorHandler()
}

// FinishAgentRunRequestService cierra una corrida a demanda en ejecucion como terminada o fallida (con su motivo)
func FinishAgentRunRequestService(idRequest primitive.ObjectID, status cmm.CatalogStatus, message *string, now time.Time) *cmm.ErrorHandler {
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	defer cancel()

	filter := bson.M{"_id": idRequest, "tag_status": cmm.AgentRequestStatusRunning.Tag, "logical_delete": false}
	update := bson.M{"$set": bson.M{
		"id_status":       status.ID,
		"tag_status":      status.Tag,
		"status":          status.Name,
		"error":           message,
		"finished_at":     now,
		"last_updated_at": now,
	}}

	result, err := models.AgentRunRequestsModel.UpdateOne(ctx, filter, update)
	if err != nil {
		return cmm.NewErrorHandler(err, "Error cerrando la corrida a demanda.", cmm.LevelDatabase, "SOPRE170")
	}
	if result.MatchedCount == 0 {
		return cmm.NewErrorHandler(fmt.Errorf("request %s", idRequest.Hex()), "La corrida a demanda ya fue cerrada.", cmm.LevelError, "SOPRE171")
	}

	return cmm.NewEmptyErrorHandler()
}
