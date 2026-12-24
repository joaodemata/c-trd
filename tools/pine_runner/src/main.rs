//! pine_runner: ejecuta un script de Pine sobre un CSV de velas y escribe en stdout un JSON con los mensajes de las
//! llamadas a alert() de cada vela. Lo llama el backtester de c-trd (backtest/pine.go), no tiene logica de negocio.
//!
//! Uso: pine_runner <timeframe> <script.pine> <velas.csv>
//!   timeframe: periodo de Pine ("60", "240", "1D", "1W", "1M")
//!   velas.csv: columnas time (UNIX en milisegundos), open, high, low, close y volume
//!
//! Salida (exit 0): {"bars": <velas>, "alerts": [{"bar": <indice desde 0>, "message": "<texto>"}]}
//! Error: el mensaje en stderr y exit 2 (argumentos), 3 (datos), 4 (compilacion) o 5 (ejecucion)

mod calendar;

use calendar::CalendarProvider;
use pine_core::{AlertConditionOutput, DefaultPineOutput, Timeframe};
use pine_lang::data::StaticProvider;
use pine_lang::ScriptBuilder;
use serde::Serialize;
use std::process::exit;

#[derive(Serialize)]
struct Alert {
    bar: usize,
    message: String,
}

#[derive(Serialize)]
struct Output {
    bars: usize,
    alerts: Vec<Alert>,
}

fn fail(code: i32, message: String) -> ! {
    eprintln!("{message}");
    exit(code)
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    if args.len() != 4 {
        fail(2, "uso: pine_runner <timeframe> <script.pine> <velas.csv>".to_string());
    }

    let timeframe: Timeframe = args[1]
        .parse()
        .unwrap_or_else(|_| fail(2, format!("temporalidad invalida: {}", args[1])));
    let code = std::fs::read_to_string(&args[2])
        .unwrap_or_else(|e| fail(2, format!("no se pudo leer el script: {e}")));
    let provider = StaticProvider::from_csv(&args[3])
        .unwrap_or_else(|e| fail(3, format!("no se pudo leer el CSV de velas: {e}")));

    let script = ScriptBuilder::<DefaultPineOutput>::with_code(&code)
        .with_timeframe(timeframe)
        .with_request_provider(Box::new(CalendarProvider::new(provider)))
        .compile()
        .unwrap_or_else(|e| fail(4, format!("el codigo Pine no compila: {e:?}")));

    // Solo las llamadas a alert() (con frecuencia); las de alertcondition() son declaraciones
    let mut output = Output { bars: 0, alerts: Vec::new() };
    let result = script.run_fn(|bar_output| {
        for alert in bar_output.alertconditions() {
            if alert.frequency.is_some() {
                output.alerts.push(Alert { bar: output.bars, message: alert.message.clone() });
            }
        }
        output.bars += 1;
    });
    if let Err(e) = result {
        fail(5, format!("error ejecutando el codigo Pine en la vela {}: {e:?}", output.bars));
    }

    let json = serde_json::to_string(&output).unwrap_or_else(|e| fail(5, format!("no se pudo escribir la salida: {e}")));
    println!("{json}");
}
