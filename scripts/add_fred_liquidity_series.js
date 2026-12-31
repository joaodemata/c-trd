// Permite 3 series de liquidez en el parametro series_id de la API FRED-SERIES-OBSERVATIONS: repo inverso (RRPONTSYD),
// caja del Tesoro en la FED (WTREGEN) y masa monetaria M2 (M2SL). No cambia las opciones existentes ni crea condiciones.
// Parametros de las condiciones que las usen:
//   RRPONTSYD y WTREGEN: units = lin, frequency = m, aggregation_method = avg
//   M2SL: units = pc1 (variacion interanual en %), el nivel sube casi siempre
// RRPONTSYD esta en miles de millones de USD y WTREGEN en millones: no comparar sus niveles ni pendientes entre si.
// Se puede ejecutar varias veces, solo agrega las que faltan.
//
// Una vez por ambiente:
//   mongosh "mongodb://<user>:<password>@localhost:27018/ctrd_dev?authSource=admin&directConnection=true" --file scripts/add_fred_liquidity_series.js

const API_TAG = "FRED-SERIES-OBSERVATIONS";
const PARAMETER = "series_id";
const NEW_SERIES = [
  { value: "RRPONTSYD", label: "Repo inverso de la FED (miles de millones USD)" },
  { value: "WTREGEN", label: "Caja del Tesoro en la FED, TGA (millones USD)" },
  { value: "M2SL", label: "Masa monetaria M2 (miles de millones USD)" },
];
// Valores que deben aceptar los otros parametros para leer las series nuevas
const REQUIRED_OPTIONS = { units: ["lin", "pc1"], frequency: ["m"], aggregation_method: ["avg"], limit: ["6"] };

print(`Base de datos: ${db.getName()}`);

const apis = db.apis.find({ tag: API_TAG, logical_delete: false }).toArray();
if (apis.length !== 1) {
  print(`Se esperaba 1 API con tag ${API_TAG} y hay ${apis.length}`);
  quit(1);
}
const api = apis[0];
const findParameter = (name) => (api.parameters || []).find((parameter) => parameter.name === name);

const series = findParameter(PARAMETER);
if (!series || !series.options || series.options.source !== "STATIC" || !Array.isArray(series.options.values)) {
  print(`El parametro ${PARAMETER} no existe o sus opciones no son STATIC, no se cambio nada.`);
  quit(1);
}

Object.entries(REQUIRED_OPTIONS).forEach(([name, values]) => {
  const parameter = findParameter(name);
  const options = parameter && parameter.options;
  values.forEach((value) => {
    if (!parameter || (options && options.source === "STATIC" && !options.values.some((option) => option.value === value))) {
      print(`AVISO: el parametro ${name} no acepta ${value}, las series nuevas lo necesitan.`);
    }
  });
});

// Cada serie se agrega solo si aun no esta, en la misma operacion que lo comprueba
let added = 0;
NEW_SERIES.forEach((option) => {
  const result = db.apis.updateOne(
    { _id: api._id, parameters: { $elemMatch: { name: PARAMETER, "options.values.value": { $ne: option.value } } } },
    { $push: { "parameters.$.options.values": option }, $set: { last_updated_at: new Date() } }
  );
  added += result.modifiedCount;
  print(`  ${option.value}: ${result.modifiedCount === 1 ? "agregada" : "ya estaba"}`);
});
print(`Listo: ${added} serie(s) agregada(s).`);

const updated = db.apis.findOne({ _id: api._id }).parameters.find((parameter) => parameter.name === PARAMETER);
print(`Series permitidas: ${updated.options.values.map((option) => option.value).join(", ")}`);
