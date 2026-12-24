//! Proveedor de datos para request.security con el simbolo del grafico: agrupa las velas del CSV en semanas y meses
//! de calendario (UTC), como TradingView. El StaticProvider de pinecone agrupa por multiplos fijos de milisegundos desde
//! 1970 (semanas de jueves a miercoles) y no soporta meses. Las demas temporalidades (minutos y dias) las resamplea
//! pinecone igual que antes.
//!
//! Cada vela agrupada lleva el time de la ultima vela del grafico que contiene: request.security la ve recien en esa
//! vela del grafico (sin lookahead, como lookahead_off en el historico de TradingView)

use pine_core::{Bar, Data, DataProvider, ProviderError, Timeframe, TimeframeUnit};
use pine_lang::data::StaticProvider;

const DAY_MS: i64 = 86_400_000;

pub struct CalendarProvider {
    inner: StaticProvider,
}

impl CalendarProvider {
    pub fn new(inner: StaticProvider) -> Self {
        Self { inner }
    }
}

impl DataProvider for CalendarProvider {
    fn request(&self, symbol: &str, timeframe: Timeframe) -> Result<Data, ProviderError> {
        let key: fn(i64, i64) -> i64 = match timeframe.unit {
            TimeframeUnit::Weekly => week_key,
            TimeframeUnit::Monthly => month_key,
            _ => return self.inner.request(symbol, timeframe),
        };

        // El simbolo se valida con el proveedor original. Con 1 minuto (nunca mayor a la separacion de las velas) entrega
        // las velas del CSV sin resamplear
        let mut data = self.inner.request(symbol, Timeframe { multiplier: 1, unit: TimeframeUnit::Minutes })?;
        let multiplier = i64::from(timeframe.multiplier.max(1));
        data.bars = group(&data.bars, |time| key(time, multiplier));
        Ok(data)
    }
}

/// Semana de calendario (lunes a domingo, UTC) agrupada de a multiplier. 1970-01-01 fue jueves: +3 dias mueve el
/// inicio de cada semana al lunes
pub fn week_key(time: i64, multiplier: i64) -> i64 {
    (time.div_euclid(DAY_MS) + 3).div_euclid(7).div_euclid(multiplier)
}

/// Mes de calendario (UTC) agrupado de a multiplier
pub fn month_key(time: i64, multiplier: i64) -> i64 {
    let (year, month) = year_month(time.div_euclid(DAY_MS));
    (year * 12 + month - 1).div_euclid(multiplier)
}

/// Año y mes (1-12) de un dia contado desde 1970-01-01 (algoritmo civil_from_days de Howard Hinnant)
fn year_month(days: i64) -> (i64, i64) {
    let z = days + 719_468;
    let era = z.div_euclid(146_097);
    let doe = z - era * 146_097;
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365;
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100);
    let mp = (5 * doy + 2) / 153;
    let month = if mp < 10 { mp + 3 } else { mp - 9 };
    let year = yoe + era * 400 + i64::from(month <= 2);
    (year, month)
}

/// Agrupa las velas consecutivas con la misma clave, como pine_lang::data::resample
fn group(bars: &[Bar], key: impl Fn(i64) -> i64) -> Vec<Bar> {
    let mut out: Vec<Bar> = Vec::new();
    let mut current = None;
    for bar in bars {
        let bucket_key = key(bar.time);
        if current == Some(bucket_key) {
            let bucket = out.last_mut().expect("existe un grupo una vez que current tiene valor");
            bucket.high = bucket.high.max(bar.high);
            bucket.low = bucket.low.min(bar.low);
            bucket.close = bar.close;
            bucket.volume += bar.volume;
            bucket.time = bar.time;
        } else {
            let mut bucket = bar.clone();
            bucket.index = out.len() as u64;
            out.push(bucket);
            current = Some(bucket_key);
        }
    }
    out
}
