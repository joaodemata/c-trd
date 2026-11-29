// Agrega id_webhook a las condiciones que no lo tienen. Es el id que recibe POST /hook/condition en lugar del _id de la
// condicion (el _id se envia al frontend a cualquier usuario, el id_webhook solo al dueño y al super usuario).
// Cada condicion recibe un ObjectId propio. Se puede ejecutar varias veces: las condiciones que ya tienen id_webhook
// no se tocan. Incluye las condiciones borradas logicamente para que todas queden con el mismo esquema.
//
//   mongosh "mongodb://localhost:27017/ctrd" --file scripts/add_condition_webhook_ids.js

const now = new Date();
const filter = { $or: [{ id_webhook: { $exists: false } }, { id_webhook: null }] };

let updated = 0;
db.conditions.find(filter, { _id: 1 }).forEach((condition) => {
  // Se repite el filtro para no pisar un id_webhook asignado entre la lectura y la escritura
  const result = db.conditions.updateOne(
    { _id: condition._id, ...filter },
    { $set: { id_webhook: new ObjectId(), last_updated_at: now } },
  );
  updated += result.modifiedCount;
});

print(`Condiciones con id_webhook nuevo: ${updated}`);
print(`Condiciones sin id_webhook: ${db.conditions.countDocuments(filter)}`);
