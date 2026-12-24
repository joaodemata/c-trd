package common

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Database client
var (
	Database *mongo.Database
	// configuration app
	AppConfig *AppConfigType
)

type ModelRegistry struct {
	Name string
	Ptr  **mongo.Collection
}

type AppConfigType struct {
	Server        *http.Server
	MongoDatabase *mongo.Database
	MongoClient   *mongo.Client
	config        interface{}
}

// ConnectDB conecta a MongoDB, inicializa las colecciones de los modelos y lo anuncia en la consola (servidor HTTP)
func ConnectDB(modelsToInit []ModelRegistry) *mongo.Database {
	database := OpenDB(modelsToInit)
	fmt.Println("Connection to MongoDB succesfull")
	fmt.Println("Connection to DB", database.Name())
	fmt.Println("All models initialized abstractly.")
	return database
}

// OpenDB igual que ConnectDB pero sin mensajes en la consola: para procesos que corren cada minuto (backtester). Los
// errores de conexion siguen terminando el proceso con log.Fatal
func OpenDB(modelsToInit []ModelRegistry) *mongo.Database {
	err := godotenv.Load()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Obtener URI de .env (asegúrate de agregarla)
	uri := os.Getenv("JM_CTRD_MDB_HOST")

	if uri == "" {
		uri = "mongodb://localhost:27017"
	}

	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		log.Fatal(err)
	}

	// Verificar conexión
	err = client.Ping(ctx, nil)
	if err != nil {
		log.Fatal("Connection failed to MongoDB:", err)
	}

	dbName := os.Getenv("JM_CTRD_MDB_NAME")

	if dbName == "" {
		dbName = "test"
	}

	database := client.Database(dbName)

	Database = database

	for _, model := range modelsToInit {
		*model.Ptr = database.Collection(model.Name)
	}

	return database
}

func GetCollection(collectionName string) *mongo.Collection {
	if collectionName == "" {
		panic(fmt.Errorf("collection name can not be empty."))
	}
	return Database.Collection(collectionName)
}

func AppConfigConstructor(srv *http.Server, mongoDatabase *mongo.Database, mongoClient *mongo.Client, config interface{}) *AppConfigType {
	return &AppConfigType{
		Server:        srv,
		MongoDatabase: mongoDatabase,
		MongoClient:   mongoClient,
		config:        config,
	}
}

// CronjobsEnabledFromEnv indica si este entorno corre los cronjobs. Solo JM_CTRD_CRON_ENABLED=false los apaga,
// asi los entornos de prueba no gastan las cuotas de las APIs externas
func CronjobsEnabledFromEnv() bool {
	return !strings.EqualFold(strings.TrimSpace(os.Getenv("JM_CTRD_CRON_ENABLED")), "false")
}
