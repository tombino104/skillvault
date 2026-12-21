<p align="center">
  <img src="docs/img/logo.svg" width="112" alt="Logo di Skillvault">
</p>

<h1 align="center">Skillvault</h1>

<p align="center">
  Il magazzino versionato delle skill dei tuoi agenti Hermes.<br>
  Ogni modifica crea una nuova versione; le vecchie restano.
</p>

<p align="center">
  <a href="https://github.com/tombino104/skillvault/releases"><img src="https://img.shields.io/github/v/release/tombino104/skillvault" alt="Ultima versione"></a>
  <a href="https://github.com/tombino104/skillvault/actions/workflows/image.yml"><img src="https://github.com/tombino104/skillvault/actions/workflows/image.yml/badge.svg" alt="Stato della build"></a>
</p>

![Elenco delle skill ed editor con la cronologia delle versioni](docs/img/editor.jpg)

## Cosa fa

- Un gruppo per agente, ognuno con le proprie skill; copia da un gruppo all'altro.
- Versioni: confronto, riattivazione, esportazione zip. Importazione di `SKILL.md` o zip.
- Categorie personali, ricerca, cestino recuperabile.
- Editor con anteprima Markdown e campi per nome e descrizione.
- Se la stessa skill esiste in più agenti, l'elenco lo dice; si confrontano le copie e si porta il contenuto dall'una all'altra.
- Selezione di più skill per copiarle in più gruppi, aggiungere una categoria o spostarle nel cestino (con «annulla»).
- Cronologia con «cosa è cambiato» e «ripristina come nuova versione».
- Temi automatico, chiaro, scuro, Nord e Solarized; cinque colori; testo dell'editor regolabile.
- Colonne ridimensionabili, vista pensata per il telefono, trascina un file per importarlo.
- Server MCP per gli agenti: vedi sotto.
- Scorciatoie: `Ctrl/Cmd+K` ricerca rapida, `Ctrl/Cmd+S` salva, `/` cerca nell'elenco.
- Un account con nome utente e cambio password.
- Un solo binario, SQLite, nessuna chiamata verso l'esterno.

Il collegamento diretto a Hermes non c'è ancora: per ora le skill si importano ed esportano. Vedi [docs/specifiche.md](docs/specifiche.md).

## Confronto tra versioni

![Differenze riga per riga tra due versioni](docs/img/confronto.jpg)

## Installazione su umbrelOS

Nell'App Store apri **Community App Stores**, aggiungi `https://github.com/tombino104/tombino104-store` e installa **Skillvault**. La password è quella che Umbrel mostra per l'app.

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
| `SKILLVAULT_USER` | `admin` | nome utente iniziale |
| `SKILLVAULT_PASSWORD` | obbligatoria al primo avvio, almeno 8 caratteri | password iniziale |
| `SKILLVAULT_RESET_ACCOUNT` | vuoto | `1` per rimettere nome e password di queste variabili (password dimenticata) |
| `SKILLVAULT_ADDR` | `:8080` | indirizzo di ascolto |
| `SKILLVAULT_DATA` | `/data` | cartella del database |
| `SKILLVAULT_SECURE_COOKIE` | vuoto | `1` se l'app è servita in HTTPS |
| `TZ` | UTC | fuso orario delle date |

Nome utente e password si cambiano dall'app (pulsante col tuo nome, in alto). Dopo il primo avvio l'account vive nel database e le variabili `SKILLVAULT_USER` e `SKILLVAULT_PASSWORD` non contano più.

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

## Server MCP

Gli agenti AI possono leggere, cercare e salvare skill collegandosi a `http://<indirizzo-di-skillvault>/mcp` (protocollo MCP su HTTP, `Authorization: Bearer <token>`).

1. In **Account → Accesso per gli agenti** crea un token per l'agente, legato a **un solo gruppo**. Il token si vede una volta sola; revocarlo è immediato.
2. Strumenti: `list_skills`, `read_skill`, `list_versions`, `save_skill`.
3. `save_skill` crea la skill o ne salva una **nuova versione** (le precedenti restano e si ripristinano dall'interfaccia); non c'è modo di cancellare né di uscire dal proprio gruppo. Le versioni salvate dagli agenti riportano `mcp: <nome token>` come origine.

Esempio per un client che accetta un URL e un'intestazione:

```json
{ "mcpServers": { "skillvault": { "url": "http://umbrel.local:8491/mcp", "headers": { "Authorization": "Bearer sv_..." } } } }
```

Il server MCP non scrive dentro Hermes: aggiorna il magazzino, da cui poi esporti o copi.
