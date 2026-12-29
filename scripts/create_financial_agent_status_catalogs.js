// Prepara la base de datos para el Financial Judge: status STATUS-PENDING-FINANCIAL-AGENT del catalogo GENERIC_STATUS
// (triggers de los agentes que esperan el veredicto del juez sobre su backtest).
// El id es fijo para que el catalogo sea el mismo en todos los ambientes (mismo valor que common/constants.go).
// Se puede ejecutar varias veces: el catalogo se crea si falta y si existe no se toca.
//
//   mongosh "mongodb://localhost:27017/ctrd" --file scripts/create_financial_agent_status_catalogs.js

const CATALOGS = [
  {
    _id: ObjectId("6b33816756f5f18dcf0b0916"),
    type_catalog: "GENERIC_STATUS",
    tag: "STATUS-PENDING-FINANCIAL-AGENT",
    name: "Pendiente del agente financiero",
    description:
      "Trigger creado por un agente que espera el veredicto del Financial Judge sobre su backtest. El hook no lo dispara.",
  },
];

const now = new Date();
const audit = {
  core_db: db.getName(),
  core_version: "1.0.0",
  user_db: "db_ctrd",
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
