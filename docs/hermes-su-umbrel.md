# Skillvault e Hermes su Umbrel

Come sono collegati, come si controlla e come si torna indietro. Per fare la configurazione usa la guida nell'app (menu utente → **Guida** → **Collegare Hermes**).

Verificato il 23 dicembre 2026 con Hermes Agent 1.0.8 e Skillvault 1.11.1: cartella, permessi, pubblicazione, comando, elenco delle skill e una conversazione in cui l'agente le nomina. Ancora da provare: un riavvio di Hermes dopo il comando.

## Com'è collegato

```
Skillvault  /hermes  ──scrive──▶  Home/Skillvault-Hermes  ◀──legge──  /opt/skillvault  Hermes
```

| App | Percorso nell'app | Accesso |
|---|---|---|
| Skillvault | `/hermes` | lettura e scrittura |
| Hermes Agent | `/opt/skillvault` | sola lettura |

- La cartella è una normale cartella di Files. Skillvault ne crea una dentro per ogni agente collegato.
- Il collegamento si imposta in Umbrel, nelle impostazioni di ciascuna app, e resta dopo gli aggiornamenti.
- Skillvault non vede i dati di Hermes: chiavi, conversazioni e skill dei profili restano fuori.

**Non spostare, rinominare o eliminare la cartella.** Senza, le due app non si avviano. Se succede, ricreala in Home con lo stesso nome.

## Il comando per ogni profilo

```bash
hermes -p designer config set skills.external_dirs '["/app/umbrel-context/skills", "/opt/skillvault/designer"]'
```

Si dà una volta per profilo, dal terminale di Hermes in Umbrel. Deve essere un elenco con tutte e due le cartelle:

- `/app/umbrel-context/skills` contiene le skill con cui Hermes conosce Umbrel. Umbrel la mette in ogni profilo.
- A ogni avvio di Hermes, Umbrel ricontrolla la voce. Un elenco lo conserva; un percorso scritto da solo lo cancella. Era l'errore del comando mostrato dalla 1.11.0.

## Controllare

Dal terminale di Hermes; nessuno di questi comandi modifica qualcosa.

| Cosa | Comando | Risultato giusto |
|---|---|---|
| Hermes vede la cartella | `grep /opt/skillvault /proc/mounts` | una riga con `ro` (sola lettura) |
| Skillvault può scriverci | `ls -ldn /opt/skillvault` | proprietario `1000` |
| Un profilo legge le skill | `hermes -p designer config get skills.external_dirs` | tutte e due le cartelle |
| Hermes trova le skill | `hermes -p designer skills list` | la skill pubblicata, `external` ed `enabled` |

In Skillvault, il passo 1 della guida segna «fatto» solo se riesce davvero a scrivere nella cartella.

## Doppioni

Se il profilo ha già una skill con lo stesso nome, Hermes usa la sua e ignora quella pubblicata, senza avvisare. In `hermes -p nome skills list` un doppione risulta `local` invece di `external`. Come toglierlo: guida nell'app → **Abbinare gli agenti**.

## Tornare indietro

- **L'ultima pubblicazione:** pagina dell'agente → **Torna alla precedente**.
- **Un agente:** pagina dell'agente → **Scollega**. Le sue skill pubblicate vengono tolte da Hermes, in Skillvault restano. Poi, nel terminale di Hermes:

  ```bash
  hermes -p designer config set skills.external_dirs '["/app/umbrel-context/skills"]'
  ```
- **Tutto:** scollega gli agenti e spegni il collegamento in Impostazioni → Hermes. Poi togli la cartella dalle impostazioni di tutte e due le app in Umbrel, e solo dopo eliminala da Files.
