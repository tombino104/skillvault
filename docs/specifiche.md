# Skillvault: specifiche della versione 1

Un magazzino self-hosted per le skill di agenti AI: le organizzi, le modifichi e non perdi mai le versioni precedenti.

## Scelte tecniche
- **Go**: un solo binario, immagine Docker piccola, pochi consumi.
- **SQLite** (driver senza CGO): un solo file in `/data`, facile da salvare.
- **Pagine generate dal server + HTMX**, editor **CodeMirror**. File statici inclusi nel binario, nessun CDN.

## Funzioni
1. **Gruppi** (es. uno per agente): crea, rinomina, elimina.
2. **Skill**: ogni skill appartiene a un gruppo. Vista "tutte" con ricerca e filtri per gruppo e categoria.
3. **Categorie** libere, assegnabili a più skill (più di una per skill).
4. **Versioni**: "Salva come nuova versione" crea v2, v3... Le versioni salvate non si sovrascrivono. Una sola è *attiva*. Si può vedere, confrontare e riattivare qualsiasi versione.
5. **Copia** di una skill in un altro gruppo. La copia è indipendente e parte dalla versione attiva.
6. **Import/export**: singolo `SKILL.md` o zip della cartella (inclusi `references/`, `scripts/`, ...). Una versione comprende tutti i file.
7. **Cestino**: le eliminazioni sono recuperabili.

## Schermata
Tema scuro, tre colonne: gruppi e categorie | elenco skill | editor con storico versioni. Pulsante **Aggiorna** manuale.

## Dati
- `groups(id, name)`
- `skills(id, group_id, name, active_version_id, deleted_at)`
- `versions(id, skill_id, number, note, source, created_at)`
- `files(version_id, path, content)`
- `categories(id, name)`, `skill_categories(skill_id, category_id)`

## Sicurezza
- Login obbligatorio; password salvata con Argon2id; limite ai tentativi.
- Cookie `HttpOnly` e `SameSite=Strict`, protezione CSRF.
- Container non root, filesystem in sola lettura tranne `/data`.
- Import: blocco di percorsi con `..` o assoluti e di link simbolici; limiti di dimensione.
- Gli script delle skill sono solo testo: mai eseguiti. Il Markdown in anteprima è sanificato.
- Nessuna chiamata verso servizi esterni.

## Dopo la versione 1: Hermes (spento di default)
- Ogni gruppo si può collegare a un agente; **Aggiorna** rileva agenti nuovi e modifiche.
- Una modifica fatta dall'agente diventa una nuova versione, mai sovrascritta.
- La versione attiva viene scritta nella cartella dell'agente, dopo aver ricontrollato che non sia cambiata.
- Rischio noto: montare i dati di Hermes espone al container anche chiavi e token. Da valutare e provare prima di costruire.
