//! Генерирует типы протокола из schema/ui-protocol.schema.json в OUT_DIR/protocol.rs.
//! Поддерживает только то, что использует схема: перечисления строк и объекты с простыми полями.
use serde_json::{Map, Value};
use std::fmt::Write as _;

const SCHEMA: &str = "schema/ui-protocol.schema.json";

fn main() {
    println!("cargo:rerun-if-changed={SCHEMA}");
    println!("cargo:rerun-if-changed=build.rs");
    let text = std::fs::read_to_string(SCHEMA).expect("read schema");
    let schema: Value = serde_json::from_str(&text).expect("schema is JSON");
    let out = generate(&schema);
    let dir = std::env::var("OUT_DIR").expect("OUT_DIR");
    std::fs::write(format!("{dir}/protocol.rs"), out).expect("write protocol.rs");

    #[cfg(target_os = "macos")]
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("macos") {
        println!("cargo:rerun-if-changed=src/macos/reopen.m");
        println!("cargo:rustc-link-lib=framework=Foundation");
        println!("cargo:rerun-if-changed=src/import_input/screen.m");
        println!("cargo:rustc-link-lib=framework=CoreGraphics");
        println!("cargo:rustc-link-lib=framework=AppKit");
        println!("cargo:rustc-link-arg=-Wl,-weak_framework,ScreenCaptureKit");
        cc::Build::new()
            .file("src/import_input/screen.m")
            .file("src/macos/reopen.m")
            .flag("-fobjc-arc")
            .compile("crown_reopen");
    }
}

fn generate(schema: &Value) -> String {
    let crown = &schema["x-crown"];
    let version = crown["version"].as_u64().expect("x-crown.version");
    let max_line = crown["maxLineBytes"]
        .as_u64()
        .expect("x-crown.maxLineBytes");
    let mut out = String::new();
    out.push_str(
        "// Сгенерировано build.rs из schema/ui-protocol.schema.json. Не редактировать.\n",
    );
    let _ = writeln!(out, "/// Версия протокола из схемы.");
    let _ = writeln!(out, "pub const PROTOCOL_VERSION: u64 = {version};");
    let _ = writeln!(out, "/// Наибольшая длина строки в байтах вместе с LF.");
    let _ = writeln!(out, "pub const MAX_LINE_BYTES: usize = {max_line};\n");
    let defs = schema["$defs"].as_object().expect("$defs");
    for (name, def) in defs {
        if let Some(values) = def.get("enum") {
            enumeration(&mut out, name, values.as_array().expect("enum array"));
        } else if def["type"] == "object" {
            structure(&mut out, name, def.as_object().expect("object"));
        } else {
            panic!("unsupported definition {name}");
        }
    }
    out
}

fn variant(value: &str) -> String {
    let mut chars = value.chars();
    let first = chars.next().expect("non-empty enum value");
    assert!(
        value.chars().all(|c| c.is_ascii_lowercase()),
        "lowercase enum value {value}"
    );
    first.to_ascii_uppercase().to_string() + chars.as_str()
}

fn enumeration(out: &mut String, name: &str, values: &[Value]) {
    let values: Vec<&str> = values
        .iter()
        .map(|v| v.as_str().expect("string enum"))
        .collect();
    let _ = writeln!(
        out,
        "#[derive(Debug, Clone, Copy, PartialEq, Eq, Hash, serde::Serialize, serde::Deserialize)]"
    );
    let _ = writeln!(out, "pub enum {name} {{");
    for v in &values {
        let _ = writeln!(out, "    #[serde(rename = \"{v}\")]\n    {},", variant(v));
    }
    let _ = writeln!(out, "}}\n");
    let _ = writeln!(out, "#[allow(dead_code)]\nimpl {name} {{");
    let _ = writeln!(out, "    pub const ALL: &[Self] = &[");
    for v in &values {
        let _ = writeln!(out, "        Self::{},", variant(v));
    }
    let _ = writeln!(out, "    ];");
    let _ = writeln!(
        out,
        "    pub fn as_str(self) -> &'static str {{\n        match self {{"
    );
    for v in &values {
        let _ = writeln!(out, "            Self::{} => \"{v}\",", variant(v));
    }
    let _ = writeln!(out, "        }}\n    }}");
    let _ = writeln!(
        out,
        "    pub fn parse(text: &str) -> Option<Self> {{\n        Self::ALL.iter().copied().find(|v| v.as_str() == text)\n    }}"
    );
    let _ = writeln!(out, "}}\n");
}

fn field_type(prop: &Value) -> String {
    if let Some(reference) = prop.get("$ref").and_then(Value::as_str) {
        return reference.rsplit('/').next().expect("ref name").to_owned();
    }
    if prop["type"] == serde_json::json!(["object", "string"]) {
        return "serde_json::Value".into();
    }
    match prop["type"].as_str().expect("property type") {
        "string" => "String".into(),
        "boolean" => "bool".into(),
        "array" => format!("Vec<{}>", field_type(&prop["items"])),
        "integer" => match prop.get("maximum").and_then(Value::as_u64) {
            Some(max) if max <= u64::from(u16::MAX) => "u16".into(),
            _ => "u64".into(),
        },
        other => panic!("unsupported type {other}"),
    }
}

fn structure(out: &mut String, name: &str, def: &Map<String, Value>) {
    let props = def["properties"].as_object().expect("properties");
    let required: Vec<&str> = def
        .get("required")
        .and_then(Value::as_array)
        .map(|r| {
            r.iter()
                .map(|v| v.as_str().expect("required name"))
                .collect()
        })
        .unwrap_or_default();
    // Порядок полей: сначала обязательные в порядке схемы, затем прочие.
    let mut order: Vec<&str> = required.clone();
    order.extend(
        props
            .keys()
            .map(String::as_str)
            .filter(|k| !required.contains(k)),
    );
    let _ = writeln!(
        out,
        "#[derive(Debug, Clone, PartialEq, Eq, serde::Serialize, serde::Deserialize)]"
    );
    if def.get("additionalProperties") == Some(&Value::Bool(false)) {
        let _ = writeln!(out, "#[serde(deny_unknown_fields)]");
    }
    let _ = writeln!(out, "pub struct {name} {{");
    for key in order {
        let ty = field_type(&props[key]);
        if required.contains(&key) {
            let _ = writeln!(out, "    pub {key}: {ty},");
        } else {
            let _ = writeln!(
                out,
                "    #[serde(default, skip_serializing_if = \"Option::is_none\")]\n    pub {key}: Option<{ty}>,"
            );
        }
    }
    let _ = writeln!(out, "}}\n");
}
