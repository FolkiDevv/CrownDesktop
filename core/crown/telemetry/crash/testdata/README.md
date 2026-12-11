# Тестовые данные пакета crash

- `windows_*.stderr`, `linux_nil.stderr` — настоящий stderr программы `generator/`, собранной как ядро
  (`go build -trimpath -ldflags "-s -w"`, Go 1.27.5) и запущенной с `GOTRACEBACK=crash`:
  `ThroneCore.exe nil|value|fatal` на Windows amd64 и `ThroneCore nil` на Linux amd64 (WSL).
  Перед падением программа печатала в stdout свои смещения от базы модуля, их берут тесты:
  - Windows: `goexit_rva=0x7e6c0 serve_rva=0xa7360 handle_rva=0xa7340 badvalue_rva=0xa73a0 mapwriter_rva=0xa7480`;
  - Linux: `goexit_rva=0x7f120 serve_rva=0x9f580 handle_rva=0x9f560 badvalue_rva=0x9f5c0 mapwriter_rva=0x9f6a0`.
- `native_record.windows.json` — запись падения клиента для фикстуры контракта
  `events/crash.native.windows.json` (дельта 1.3.0) с лишним полем `qt_version`.

`generator/` — отдельный модуль внутри `testdata`, `go build ./...` ядра его не собирает.
