# Готовность поставки Go/Rust (#310)

Проверка доказательств перед первым preview, следующим preview и stable. Порядок работы, базовые ссылки и пробелы — в [docs/design/migration/readiness.md](../../docs/design/migration/readiness.md).

| Файл | Что делает |
|---|---|
| `matrix.py` | Строки матрицы: вход, ожидаемое, проверки, рубеж, стоп-условие при провале |
| `readiness.py` | `rows`, `candidate`, `template`, `check`. Только читает файлы, приложение не запускает, ничего не публикует |
| `test_readiness.py` | Синтетические доказательства во временных папках |

```bash
python -B experiments/release-310/readiness.py rows --gate preview-first
python -B -m unittest discover -s experiments/release-310 -v
```

Python 3.9+ без пакетов, `git` для проверки блокирующих ошибок.
