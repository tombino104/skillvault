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

## Hermes (spento di default)
- Le due app condividono solo una cartella di scambio; Skillvault non monta i dati di Hermes, che contengono chiavi e token.
- Ogni agente si collega a un profilo; Hermes legge la sua sottocartella con `skills.external_dirs`.
- Si pubblica a mano, un agente alla volta, dopo aver ricontrollato che nulla sia cambiato da quando si è aperta la pagina.
- Una modifica fatta su Hermes viene segnalata, mai sovrascritta senza una scelta; può diventare una nuova versione.
- Le skill nate su Hermes non si toccano. Lo stato prima dell'ultima pubblicazione resta da parte.
