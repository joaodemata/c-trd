// Prepara la base de datos para la empresa de agentes (fase 1): catalogos AGENT_PROPOSAL_TYPE (asset, ajustar o
// retirar condicion, callback y feature) y AGENT_PROPOSAL_STATUS (pendiente, aprobada, rechazada e implementada).
// Tambien deja reviews: [] en las corridas que ya existian. Los indices estan en scripts/ensure_indexes.js (el deploy lo ejecuta).
// Los ids son fijos para que el catalogo sea el mismo en todos los ambientes (mismos valores que common/constants.go).
// Se puede ejecutar varias veces: los catalogos se crean si faltan y si existen no se tocan.
//
//   mongosh "mongodb://localhost:27017/ctrd" --file scripts/create_agent_proposal_catalogs.js

const CATALOGS = [
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e57"),
    type_catalog: "AGENT_PROPOSAL_TYPE",
    tag: "PROPOSAL-ASSET",
    name: "Asset nuevo",
    description: "La empresa de agentes propone cubrir un asset que aun no existe.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e58"),
    type_catalog: "AGENT_PROPOSAL_TYPE",
    tag: "PROPOSAL-CONDITION-ADJUST",
    name: "Ajustar condicion",
    description: "Cambiar los parametros de una condicion activa o inactiva.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e59"),
    type_catalog: "AGENT_PROPOSAL_TYPE",
    tag: "PROPOSAL-CONDITION-RETIRE",
    name: "Retirar condicion",
    description: "Eliminar una condicion activa o inactiva que no funciona.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e5a"),
    type_catalog: "AGENT_PROPOSAL_TYPE",
    tag: "PROPOSAL-CALLBACK",
    name: "Callback nuevo",
    description: "Un callback o provider nuevo en Go para evaluar condiciones.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e5b"),
    type_catalog: "AGENT_PROPOSAL_TYPE",
    tag: "PROPOSAL-FEATURE",
    name: "Feature",
    description: "Una funcionalidad nueva del sistema.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e5c"),
    type_catalog: "AGENT_PROPOSAL_STATUS",
    tag: "PROPOSAL-PENDING",
    name: "Pendiente",
    description: "Esperando la revision del super usuario.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e5d"),
    type_catalog: "AGENT_PROPOSAL_STATUS",
    tag: "PROPOSAL-APPROVED",
    name: "Aprobada",
    description: "El super usuario la aprobo, se puede implementar.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e5e"),
    type_catalog: "AGENT_PROPOSAL_STATUS",
    tag: "PROPOSAL-REJECTED",
    name: "Rechazada",
    description: "El super usuario la rechazo, el motivo queda en review_comment.",
  },
  {
    _id: ObjectId("6b1c395929ca7bd57ec23e5f"),
    type_catalog: "AGENT_PROPOSAL_STATUS",
    tag: "PROPOSAL-IMPLEMENTED",
    name: "Implementada",
    description: "Lo que proponia ya esta hecho.",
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

// Las corridas anteriores no tenian revisiones
const migrated = db.agent_runs.updateMany({ reviews: { $exists: false } }, { $set: { reviews: [] } });
print(`agent_runs sin reviews: ${migrated.modifiedCount} actualizadas`);

print("Catalogos de la empresa de agentes listos");
