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

![Elenco delle skill ed editor con la cronologia delle versioni](internal/web/static/guide/editor.jpg)

La guida completa è dentro l'app: menu utente → **Guida**.

## Cosa fa

- Ogni agente ha le proprie skill; copia da un agente all'altro.
- Versioni: confronto, riattivazione, esportazione zip. Importazione di `SKILL.md` o zip.
- Categorie che raggruppano gli agenti, menu ad albero, pannelli richiudibili e skill a schermo intero, ricerca, cestino recuperabile e svuotabile (con backup automatico prima).
- Editor con anteprima Markdown e campi per nome e descrizione.
- Se la stessa skill esiste in più agenti, l'elenco lo dice; si confrontano le copie e si porta il contenuto dall'una all'altra.
- Selezione di più skill per copiarle in più agenti o spostarle nel cestino (con «annulla»).
- Cronologia con «cosa è cambiato» e «ripristina come nuova versione».
- Storia sempre visibile: una tacca per versione nell'elenco, un righello cliccabile nella scheda.
- Temi automatico, chiaro, scuro, Nord e Solarized; sei colori; testo dell'editor regolabile.
- Colonne ridimensionabili, vista pensata per il telefono, trascina un file per importarlo.
- Server MCP per far scrivere e organizzare le skill a un agente: vedi sotto.
- Scorciatoie: `Ctrl/Cmd+K` ricerca rapida, `Ctrl/Cmd+S` salva, `/` cerca nell'elenco.
- Un account con nome utente e cambio password.
- Pubblicazione su Hermes, un agente alla volta: vedi che cosa cambia, pubblichi, torni indietro. Spenta finché non la accendi: vedi [sotto](#pubblicare-su-hermes).
- Un solo binario, SQLite, nessuna chiamata verso l'esterno.

## Confronto tra versioni

![Differenze riga per riga tra due versioni](internal/web/static/guide/confronto.jpg)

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
| `SKILLVAULT_HERMES_DIR` | `/hermes` | cartella condivisa con Hermes; se non esiste, il collegamento non è disponibile |
| `SKILLVAULT_HERMES_PATH` | `/opt/skillvault` | la stessa cartella, come la vede Hermes |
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

Le regole dell'interfaccia sono in [DESIGN.md](DESIGN.md).

Le librerie in `internal/web/static/lib` (htmx, CodeMirror) mantengono le proprie licenze.

## Backup

Il database si copia da solo in `backups/` dentro la cartella dati (di norma ogni giorno, 14 copie). Da **Impostazioni → Archivio e backup** cambi la frequenza, fai una copia, la scarichi o la ripristini. Le copie stanno sullo stesso disco: scaricane una ogni tanto.

## Pubblicare su Hermes

Skillvault scrive le skill in una cartella condivisa e Hermes le legge da lì (`skills.external_dirs`). Skillvault non entra nei dati di Hermes, e le skill che hai già nei profili non vengono toccate.

1. Crea una cartella vuota, per esempio `Skillvault-Hermes`, e montala in tutte e due le app. L'utente di Skillvault (`1000` su Umbrel) deve poterci scrivere.

   | App | Percorso nell'app | Accesso |
   |---|---|---|
   | Skillvault | `/hermes` | lettura e scrittura |
   | Hermes Agent | `/opt/skillvault` | sola lettura |

   Su umbrelOS si fa dalle impostazioni di ogni app, senza modificare file. La scelta resta dopo gli aggiornamenti. Non eliminare la cartella: le due app non partirebbero.
2. In Skillvault: **Impostazioni → Hermes → Accendi**.
3. Apri un agente, premi **Pubblica su Hermes** e scrivi il nome del suo profilo.
4. Dai a Hermes il comando che la pagina ti mostra, una volta per profilo:

   ```bash
   hermes -p designer config set skills.external_dirs '["/app/umbrel-context/skills", "/opt/skillvault/designer"]'
   ```

   La prima cartella è quella delle skill di Umbrel; fuori da Umbrel non esiste e Hermes la salta. Se il profilo legge altre cartelle, aggiungile all'elenco.
5. Pubblica. Vale dalla prossima conversazione.

I passaggi completi sono nell'app: menu utente → **Guida** → **Collegare Hermes**. La guida segna da sola i passi già fatti; **Abbinare gli agenti** spiega nomi e doppioni. Come funziona e come si annulla: [docs/hermes-su-umbrel.md](docs/hermes-su-umbrel.md).

Se il profilo ha già una skill con lo stesso nome, Hermes usa la sua e ignora quella pubblicata. Con «Torna alla precedente» rimetti la pubblicazione di prima; ripetuto, torna a quella di adesso.

Se dai a Hermes anche la scrittura, gli agenti possono modificare le skill pubblicate: Skillvault te lo segnala, non le sovrascrive da solo e può prendere la modifica come nuova versione.

## Server MCP

Serve in fase di configurazione: un agente AI scrive e organizza le skill per te, collegandosi a `http://<indirizzo-di-skillvault>/mcp` (protocollo MCP su HTTP, `Authorization: Bearer <token>`). Non è il canale con cui gli agenti usano le skill.

1. In **Impostazioni → Configurazione tramite agente** crea un token. Si vede una volta sola e dà accesso a tutte le skill: revocalo quando hai finito.
2. Strumenti:
   - agenti: `list_agents`, `create_agent`, `rename_agent`, `delete_agent` (solo se senza skill);
   - categorie (raggruppano gli agenti): `list_categories`, `create_category`, `delete_category`, `set_agent_category`;
   - skill: `list_skills`, `read_skill`, `save_skill`, `copy_skill`, `delete_skill` (cestino), `restore_skill`, `empty_trash`;
   - versioni: `list_versions`, `activate_version`.
3. Non può toccare l'account né i token. Le versioni salvate riportano `mcp: <nome token>` come origine.

Esempio per un client che accetta un URL e un'intestazione:

```json
{ "mcpServers": { "skillvault": { "url": "http://umbrel.local:8491/mcp", "headers": { "Authorization": "Bearer sv_..." } } } }
```

Il server MCP non scrive dentro Hermes: aggiorna il magazzino. Su Hermes arriva solo ciò che pubblichi tu.
