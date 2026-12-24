package testutil

// Helpers de las pruebas que usan MongoDB. Cada paquete de pruebas que los usa llama RunWithMongo desde su TestMain:
// se arranca un mongod temporal (replica set de un nodo, las transacciones no funcionan en standalone), se conectan
// los modelos y al terminar se detiene y se borran sus datos. Si no hay MongoDB instalado las pruebas con MongoDB se
// omiten (t.Skip) y las demas corren igual, asi `go test ./...` sigue pasando en cualquier maquina.
//
// Busqueda del servidor, en orden: JM_CTRD_TEST_MONGOD (ruta a mongod), mongod en el PATH, las instalaciones de
// Windows en C:\Program Files\MongoDB\Server\<version>\bin y por ultimo Docker con la imagen de produccion.
// JM_CTRD_TEST_MONGO=off apaga las pruebas con MongoDB.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	cmm "c_trd/common"
	"c_trd/models"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	mongoDatabaseName = "ctrd_test"
	mongoReplicaSet   = "rs0"
	mongoStartTimeout = 60 * time.Second
	// Prefijo de las carpetas temporales y de los contenedores, sirve para limpiar los que quedaron de corridas cortadas
	mongoTempPrefix = "ctrd-test-mongo-"
	// Misma imagen que deploy/docker-compose.yml
	mongoDockerImage = "mongo:8.0"
	// Label del contenedor con el PID del proceso de pruebas que lo creo
	mongoDockerOwnerLabel = "ctrd-test-mongo-owner"
	// Archivo de la carpeta temporal con "<pid de las pruebas> <pid de mongod>"
	mongoOwnerFile = "owner.pid"
)

var (
	mongoReady      bool
	mongoSkipReason = "el TestMain del paquete no llama a testutil.RunWithMongo"
)

// mongoInstance servidor temporal ya arrancado. host es la direccion con la que se registra el miembro del replica set
type mongoInstance struct {
	uri  string
	host string
	logs func() string
	stop func()
}

// RunWithMongo arranca el MongoDB temporal, conecta cmm.Database, cmm.AppConfig y los modelos de models.RegistryList,
// corre las pruebas y al final detiene el servidor. Se usa desde TestMain: os.Exit(testutil.RunWithMongo(m)).
// Si no hay MongoDB las pruebas corren igual y las que llaman RequireMongo se omiten
func RunWithMongo(m *testing.M) int {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("JM_CTRD_TEST_MONGO")), "off") {
		mongoSkipReason = "JM_CTRD_TEST_MONGO=off"
		return m.Run()
	}

	cleanStaleMongo()

	instance, err := startMongo()
	if err != nil {
		mongoSkipReason = err.Error()
		fmt.Fprintf(os.Stderr, "testutil: se omiten las pruebas con MongoDB: %v\n", err)
		return m.Run()
	}
	defer instance.stop()

	client, err := connectMongo(instance)
	if err != nil {
		// Hay servidor pero no arranco: es un problema real, no se omite
		fmt.Fprintf(os.Stderr, "testutil: MongoDB no quedo listo: %v\n%s\n", err, instance.logs())
		return 1
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
		defer cancel()
		_ = client.Disconnect(ctx)
	}()

	database := client.Database(mongoDatabaseName)
	cmm.Database = database
	cmm.AppConfig = cmm.AppConfigConstructor(nil, database, client, nil)
	for _, model := range models.RegistryList {
		*model.Ptr = database.Collection(model.Name)
	}
	mongoReady = true

	return m.Run()
}

// RequireMongo omite la prueba si no hay MongoDB y si hay vacia todas las colecciones (los indices se mantienen), asi
// cada prueba empieza con la base vacia. Las pruebas que la usan no pueden llamar t.Parallel: comparten la base
func RequireMongo(t testing.TB) {
	t.Helper()
	if !mongoReady {
		t.Skipf("sin MongoDB: %s", mongoSkipReason)
	}

	ctx := MongoContext(t)
	names, err := cmm.Database.ListCollectionNames(ctx, bson.D{})
	if err != nil {
		t.Fatalf("no se pudieron listar las colecciones: %v", err)
	}
	for _, name := range names {
		if strings.HasPrefix(name, "system.") {
			continue
		}
		if _, err := cmm.Database.Collection(name).DeleteMany(ctx, bson.D{}); err != nil {
			t.Fatalf("no se pudo vaciar la coleccion %s: %v", name, err)
		}
	}
}

// MongoContext contexto con el timeout de las llamadas a la base (cmm.DBTimeout), se cancela al terminar la prueba
func MongoContext(t testing.TB) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
	t.Cleanup(cancel)
	return ctx
}

// InsertDocuments inserta los documentos en la coleccion y detiene la prueba si falla
func InsertDocuments(t testing.TB, collection *mongo.Collection, documents ...any) {
	t.Helper()
	if _, err := collection.InsertMany(MongoContext(t), documents); err != nil {
		t.Fatalf("no se pudieron insertar los documentos en %s: %v", collection.Name(), err)
	}
}

// FindByID lee el documento con ese _id y detiene la prueba si no existe
func FindByID[T any](t testing.TB, collection *mongo.Collection, id primitive.ObjectID) T {
	t.Helper()
	var result T
	if err := collection.FindOne(MongoContext(t), bson.M{"_id": id}).Decode(&result); err != nil {
		t.Fatalf("no se encontro %s en %s: %v", id.Hex(), collection.Name(), err)
	}
	return result
}

// CountDocuments cuenta los documentos de la coleccion que cumplen el filtro
func CountDocuments(t testing.TB, collection *mongo.Collection, filter bson.M) int64 {
	t.Helper()
	count, err := collection.CountDocuments(MongoContext(t), filter)
	if err != nil {
		t.Fatalf("no se pudo contar en %s: %v", collection.Name(), err)
	}
	return count
}

// CreateIndex crea el indice para la prueba y lo borra al terminar, asi no afecta a las demas pruebas del paquete.
// Los indices de los ambientes los crea scripts/ensure_indexes.js en cada deploy, no el codigo
func CreateIndex(t testing.TB, collection *mongo.Collection, index mongo.IndexModel) {
	t.Helper()
	name, err := collection.Indexes().CreateOne(MongoContext(t), index)
	if err != nil {
		t.Fatalf("no se pudo crear el indice en %s: %v", collection.Name(), err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), cmm.DBTimeout)
		defer cancel()
		_, _ = collection.Indexes().DropOne(ctx, name)
	})
}

// InsertCatalogs inserta los catalogos de common/constants.go con su type_catalog, con los mismos ids que los
// scripts de scripts/ crean en cada ambiente
func InsertCatalogs(t testing.TB, typeCatalog string, catalogs ...cmm.CatalogStatus) {
	t.Helper()
	documents := make([]any, 0, len(catalogs))
	for _, catalog := range catalogs {
		documents = append(documents, models.CatalogsModelType{
			ID:          catalog.ID,
			TypeCatalog: typeCatalog,
			Tag:         catalog.Tag,
			Name:        catalog.Name,
			CreatedDate: time.Now().UTC(),
		})
	}
	InsertDocuments(t, models.CatalogsModel, documents...)
}

// startMongo arranca mongod si esta instalado y si no un contenedor de Docker
func startMongo() (mongoInstance, error) {
	if mongodPath := findMongod(); mongodPath != "" {
		return startMongodProcess(mongodPath)
	}
	if _, err := exec.LookPath("docker"); err == nil {
		return startMongoDocker()
	}
	return mongoInstance{}, errors.New("no se encontro mongod ni docker (instala MongoDB o define JM_CTRD_TEST_MONGOD con la ruta de mongod)")
}

// findMongod retorna la ruta de mongod o "" si no esta instalado
func findMongod() string {
	if path := strings.TrimSpace(os.Getenv("JM_CTRD_TEST_MONGOD")); path != "" {
		return path
	}
	if path, err := exec.LookPath("mongod"); err == nil {
		return path
	}
	if runtime.GOOS != "windows" {
		return ""
	}

	// El instalador de Windows no agrega mongod al PATH. Se usa la version mas nueva instalada
	matches, _ := filepath.Glob(`C:\Program Files\MongoDB\Server\*\bin\mongod.exe`)
	slices.SortFunc(matches, compareVersionPaths)
	if len(matches) == 0 {
		return ""
	}
	return matches[len(matches)-1]
}

// compareVersionPaths ordena las rutas ...\Server\<version>\bin\mongod.exe por version numerica (10.0 despues de 8.0)
func compareVersionPaths(a, b string) int {
	versionA := strings.Split(filepath.Base(filepath.Dir(filepath.Dir(a))), ".")
	versionB := strings.Split(filepath.Base(filepath.Dir(filepath.Dir(b))), ".")
	for i := 0; i < len(versionA) && i < len(versionB); i++ {
		numberA, _ := strconv.Atoi(versionA[i])
		numberB, _ := strconv.Atoi(versionB[i])
		if numberA != numberB {
			return numberA - numberB
		}
	}
	return len(versionA) - len(versionB)
}

// startMongodProcess arranca mongod con una carpeta temporal y un puerto libre. Cada paquete de pruebas tiene el suyo
func startMongodProcess(mongodPath string) (mongoInstance, error) {
	dir, err := os.MkdirTemp("", mongoTempPrefix+"*")
	if err != nil {
		return mongoInstance{}, fmt.Errorf("no se pudo crear la carpeta temporal: %w", err)
	}
	dataDir := filepath.Join(dir, "data")
	logPath := filepath.Join(dir, "mongod.log")
	if err := os.Mkdir(dataDir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return mongoInstance{}, fmt.Errorf("no se pudo crear la carpeta de datos: %w", err)
	}

	port, err := freePort()
	if err != nil {
		_ = os.RemoveAll(dir)
		return mongoInstance{}, err
	}

	cmd := exec.Command(mongodPath,
		"--replSet", mongoReplicaSet,
		"--port", strconv.Itoa(port),
		"--bind_ip", "127.0.0.1",
		"--dbpath", dataDir,
		"--logpath", logPath,
		// Varios paquetes corren a la vez: cada mongod usa poca memoria
		"--wiredTigerCacheSizeGB", "0.25",
		"--setParameter", "diagnosticDataCollectionEnabled=false",
	)
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(dir)
		return mongoInstance{}, fmt.Errorf("no se pudo arrancar %s: %w", mongodPath, err)
	}

	owner := fmt.Sprintf("%d %d", os.Getpid(), cmd.Process.Pid)
	_ = os.WriteFile(filepath.Join(dir, mongoOwnerFile), []byte(owner), 0o600)

	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	host := fmt.Sprintf("127.0.0.1:%d", port)
	return mongoInstance{
		uri:  "mongodb://" + host + "/?directConnection=true",
		host: host,
		logs: func() string { return tailFile(logPath, 20) },
		stop: func() {
			_ = cmd.Process.Kill()
			<-exited
			removeAllRetry(dir)
		},
	}, nil
}

// startMongoDocker arranca un contenedor con la imagen de produccion en un puerto libre de localhost
func startMongoDocker() (mongoInstance, error) {
	name := fmt.Sprintf("%s%d-%d", mongoTempPrefix, os.Getpid(), time.Now().UnixNano())
	output, err := exec.Command("docker", "run", "-d", "--rm",
		"--name", name,
		"--label", fmt.Sprintf("%s=%d", mongoDockerOwnerLabel, os.Getpid()),
		"-p", "127.0.0.1::27017",
		mongoDockerImage,
		"--replSet", mongoReplicaSet, "--bind_ip_all",
	).CombinedOutput()
	if err != nil {
		return mongoInstance{}, fmt.Errorf("docker no pudo arrancar %s: %v: %s", mongoDockerImage, err, strings.TrimSpace(string(output)))
	}

	stop := func() { _ = exec.Command("docker", "rm", "-f", name).Run() }

	output, err = exec.Command("docker", "port", name, "27017/tcp").Output()
	if err != nil {
		stop()
		return mongoInstance{}, fmt.Errorf("no se pudo leer el puerto del contenedor: %w", err)
	}
	address := strings.TrimSpace(strings.SplitN(string(output), "\n", 2)[0])
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		stop()
		return mongoInstance{}, fmt.Errorf("puerto del contenedor invalido %q: %w", address, err)
	}

	return mongoInstance{
		uri: "mongodb://127.0.0.1:" + port + "/?directConnection=true",
		// Dentro del contenedor el miembro del replica set se ve a si mismo en localhost:27017
		host: "localhost:27017",
		logs: func() string {
			output, _ := exec.Command("docker", "logs", "--tail", "20", name).CombinedOutput()
			return string(output)
		},
		stop: stop,
	}, nil
}

// connectMongo espera a que el servidor responda, inicia el replica set y espera a que sea PRIMARY
func connectMongo(instance mongoInstance) (*mongo.Client, error) {
	ctx, cancel := context.WithTimeout(context.Background(), mongoStartTimeout)
	defer cancel()

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(instance.uri))
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*mongo.Client, error) {
		_ = client.Disconnect(context.Background())
		return nil, err
	}

	if err := waitMongo(ctx, func(stepCtx context.Context) bool { return client.Ping(stepCtx, nil) == nil }); err != nil {
		return fail(fmt.Errorf("el servidor no respondio: %w", err))
	}

	initiate := bson.D{{Key: "replSetInitiate", Value: bson.D{
		{Key: "_id", Value: mongoReplicaSet},
		{Key: "members", Value: bson.A{bson.D{{Key: "_id", Value: 0}, {Key: "host", Value: instance.host}}}},
	}}}
	if err := client.Database("admin").RunCommand(ctx, initiate).Err(); err != nil {
		return fail(fmt.Errorf("no se pudo iniciar el replica set: %w", err))
	}

	isPrimary := func(stepCtx context.Context) bool {
		var hello struct {
			IsWritablePrimary bool `bson:"isWritablePrimary"`
		}
		err := client.Database("admin").RunCommand(stepCtx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello)
		return err == nil && hello.IsWritablePrimary
	}
	if err := waitMongo(ctx, isPrimary); err != nil {
		return fail(fmt.Errorf("el replica set no llego a PRIMARY: %w", err))
	}

	return client, nil
}

// waitMongo repite check hasta que retorne true o se acabe ctx
func waitMongo(ctx context.Context, check func(context.Context) bool) error {
	for {
		stepCtx, cancel := context.WithTimeout(ctx, time.Second)
		ok := check(stepCtx)
		cancel()
		if ok {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// cleanStaleMongo detiene y borra los servidores que quedaron de corridas cortadas (Ctrl+C o panic): los que su
// proceso de pruebas ya no existe
func cleanStaleMongo() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), mongoTempPrefix+"*"))
	for _, dir := range dirs {
		content, err := os.ReadFile(filepath.Join(dir, mongoOwnerFile))
		if err != nil {
			continue
		}
		var ownerPID, mongodPID int
		if _, err := fmt.Sscanf(string(content), "%d %d", &ownerPID, &mongodPID); err != nil || processAlive(ownerPID) {
			continue
		}
		// Solo se mata el proceso si mongod.lock todavia tiene su PID: evita matar otro proceso que reuso el PID
		lock, _ := os.ReadFile(filepath.Join(dir, "data", "mongod.lock"))
		if strings.TrimSpace(string(lock)) == strconv.Itoa(mongodPID) {
			if process, err := os.FindProcess(mongodPID); err == nil {
				_ = process.Kill()
			}
		}
		removeAllRetry(dir)
	}

	if _, err := exec.LookPath("docker"); err != nil {
		return
	}
	format := fmt.Sprintf(`{{.ID}} {{.Label "%s"}}`, mongoDockerOwnerLabel)
	output, err := exec.Command("docker", "ps", "--filter", "label="+mongoDockerOwnerLabel, "--format", format).Output()
	if err != nil {
		return
	}
	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			continue
		}
		ownerPID, err := strconv.Atoi(fields[1])
		if err != nil || processAlive(ownerPID) {
			continue
		}
		_ = exec.Command("docker", "rm", "-f", fields[0]).Run()
	}
}

// processAlive indica si existe el proceso. En Windows FindProcess falla si no existe; en los demas siempre
// funciona y se prueba con la senal 0
func processAlive(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		_ = process.Release()
		return true
	}
	return process.Signal(syscall.Signal(0)) == nil
}

// freePort pide un puerto libre al sistema
func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("no se encontro un puerto libre: %w", err)
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

// removeAllRetry borra la carpeta. En Windows los archivos de un proceso recien terminado pueden seguir bloqueados
// unos instantes
func removeAllRetry(dir string) {
	for range 10 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// tailFile retorna las ultimas lineas del archivo, para mostrar el log de mongod si no arranca
func tailFile(path string, lines int) string {
	content, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	all := strings.Split(strings.TrimRight(string(content), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}
