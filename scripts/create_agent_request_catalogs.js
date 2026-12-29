// Prepara la base de datos para las corridas a demanda de los agentes: catalogos AGENT_INSTRUCTION_STATUS (instruccion
// del super usuario pendiente o leida por la empresa), AGENT_REQUEST_FLOW (empresa de agentes o agentes de las tesis) y
// AGENT_REQUEST_STATUS (pendiente, en ejecucion, terminada y fallida). Los indices estan en scripts/ensure_indexes.js
// (el deploy lo ejecuta). Los ids son fijos para que el catalogo sea el mismo en todos los ambientes (mismos valores que
// common/constants.go). Se puede ejecutar varias veces: los catalogos se crean si faltan y si existen no se tocan.
//
//   mongosh "mongodb://localhost:27017/ctrd" --file scripts/create_agent_request_catalogs.js

const CATALOGS = [
  {
    _id: ObjectId("6b338e973cd2d67497d72869"),
    type_catalog: "AGENT_INSTRUCTION_STATUS",
    tag: "INSTRUCTION-PENDING",
    name: "Pendiente",
    description: "La siguiente corrida de la empresa de agentes la leera.",
  },
  {
    _id: ObjectId("6b338e97469ca59c01b01602"),
    type_catalog: "AGENT_INSTRUCTION_STATUS",
    tag: "INSTRUCTION-CONSUMED",
    name: "Leida por la empresa",
    description: "Una corrida de la empresa que termino bien la leyo, queda en id_company_run.",
  },
  {
    _id: ObjectId("6b338e97fbb87843a26121b3"),
    type_catalog: "AGENT_REQUEST_FLOW",
    tag: "REQUEST-FLOW-COMPANY",
    name: "Empresa de agentes",
    description: "Analistas y CEO: proponen tesis y propuestas y escriben el memo.",
  },
  {
    _id: ObjectId("6b338e97e772d9f43611a836"),
    type_catalog: "AGENT_REQUEST_FLOW",
    tag: "REQUEST-FLOW-AGENTS",
    name: "Agentes de las tesis",
    description: "Procesan la cola de tesis (condiciones, trigger y Pine) y luego la fase del Financial Judge.",
  },
  {
    _id: ObjectId("6b338e9795e786fa05262ab6"),
    type_catalog: "AGENT_REQUEST_STATUS",
    tag: "REQUEST-PENDING",
    name: "Pendiente",
    description: "Esperando que el runner del servidor la tome.",
  },
  {
    _id: ObjectId("6b338e97b22e8edb74568bb2"),
    type_catalog: "AGENT_REQUEST_STATUS",
    tag: "REQUEST-RUNNING",
    name: "En ejecucion",
    description: "El runner la esta ejecutando.",
  },
  {
    _id: ObjectId("6b338e9709385e195cdbc017"),
    type_catalog: "AGENT_REQUEST_STATUS",
    tag: "REQUEST-DONE",
    name: "Terminada",
    description: "El flujo termino sin errores.",
  },
  {
    _id: ObjectId("6b338e978bdc37b97564f23b"),
    type_catalog: "AGENT_REQUEST_STATUS",
    tag: "REQUEST-FAILED",
    name: "Fallida",
    description: "El flujo fallo o el runner no la cerro a tiempo, el motivo queda en error.",
  },
];

const now = new Date();
const audit = {
  core_db: db.getName(),
  core_version: "1.0.0",
  user_db: process.env.JM_CTRD_MDB_USER || "",
  schema_db: "1.0.0",
};

for (const catalog of CATALOGS) {
  const result = db.catalogs.updateOne(
    { _id: catalog._id },
    {
      $setOnInsert: {
        ...catalog,
        configs: {},
        last_updated_at: now,
        created_date: now,
        logical_delete: false,
        ...audit,
      },
    },
    { upsert: true },
  );
  print(
    `${catalog.type_catalog} ${catalog.tag}: ${result.upsertedCount === 1 ? "creado" : "ya existia"}`,
  );
}

print("Catalogos de las corridas a demanda listos");
