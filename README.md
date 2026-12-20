# Skillvault

Magazzino versionato per le skill degli agenti Hermes. Ogni modifica crea una nuova versione; le vecchie restano.

- Un gruppo per agente, ognuno con le proprie skill; copia da un gruppo all'altro.
- Versioni: confronto, riattivazione, esportazione zip. Importazione di `SKILL.md` o zip.
- Categorie personali, ricerca, cestino recuperabile.
- Un solo binario, SQLite, nessuna chiamata verso l'esterno.

Il collegamento diretto a Hermes non c'è ancora: per ora le skill si importano ed esportano. Vedi [docs/specifiche.md](docs/specifiche.md).

## Avvio con Docker

```bash
echo 'SKILLVAULT_PASSWORD=scegli-una-password-lunga' > .env
```

```bash
docker compose up -d --build
```

Poi apri `http://indirizzo-del-server:8080`.

| Variabile | Predefinito | |
|---|---|---|
| `SKILLVAULT_PASSWORD` | obbligatoria, almeno 8 caratteri | password di accesso |
| `SKILLVAULT_ADDR` | `:8080` | indirizzo di ascolto |
| `SKILLVAULT_DATA` | `/data` | cartella del database |
| `SKILLVAULT_SECURE_COOKIE` | vuoto | `1` se l'app è servita in HTTPS |
| `TZ` | UTC | fuso orario delle date |

In HTTP la password viaggia in chiaro sulla rete: fuori dalla rete di casa usa HTTPS o una VPN.

## Backup

Ferma il container e copia tutto il volume `skillvault-data`.

## Sviluppo

```bash
go test ./...
```

```bash
SKILLVAULT_PASSWORD=password-di-prova SKILLVAULT_DATA=./data go run .
```

Le librerie in `internal/web/static/lib` (htmx, CodeMirror) mantengono le proprie licenze.
