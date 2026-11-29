// Prepara la base de datos para eliminar y revivir condiciones y triggers: status STATUS-DEAD del catalogo
// GENERIC_STATUS y la razon de cancelacion CANCEL-DELETED (oportunidades en curso de una condicion o trigger eliminado).
// Los ids son fijos para que el catalogo sea el mismo en todos los ambientes (mismos valores que common/constants.go).
// Se puede ejecutar varias veces: los catalogos se crean si faltan y si existen no se tocan.
//
//   mongosh "mongodb://localhost:27017/ctrd" --file scripts/create_dead_status_catalogs.js

const CATALOGS = [
  {
    _id: ObjectId("6b0af2dea92bada4641b4943"),
    type_catalog: "GENERIC_STATUS",
    tag: "STATUS-DEAD",
    name: "Eliminado",
    description:
      "Eliminado por el super usuario. No se evalua ni se dispara hasta que se reviva.",
  },
  {
    _id: ObjectId("6b0af2de0bbd50a0aea110bf"),
    type_catalog: "CANCEL_REASON",
    tag: "CANCEL-DELETED",
    name: "La oportunidad fue eliminada.",
    description:
      "Se elimino una condicion o el trigger de la oportunidad mientras estaba en curso.",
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
