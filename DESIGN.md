# Sistema visivo di Skillvault

Riferimento per ogni modifica all'interfaccia. Regole di partenza: plugin `anti-slop-design-skills` (MIT).

VARIANCE 4 · MOTION 2 · DENSITY 7: è uno strumento di lavoro, non una vetrina.

## Idea
Uno schedario di metallo: grigio-verde, spigoli quasi vivi, righe al posto dei riquadri, etichette d'ottone.

## Elemento firma (uno solo)
**La riga delle versioni**: ogni skill mostra la propria storia come una fila di tacche, una per versione, con l'attiva accesa. È ciò che l'app fa di diverso: non butta via niente.
Compare nell'elenco (tacche), nella scheda (righello cliccabile) e nel marchio (lo strato in cima è quello attivo).

## Colore
- Neutri grigio-verdi: `--bg` area di lavoro, `--panel` struttura, `--field` campi, `--line` righe.
- **Un solo accento, ottone** (`--accent`), e significa «versione attiva». Oltre a questo solo: focus, caselle spuntate, copie nel grafo. Mai su pulsanti, link o selezioni.
- Pulsante principale: inchiostro pieno (`--text` su `--bg`). Rosso solo per errori ed eliminazioni.
- L'utente può cambiare tema e accento dalle impostazioni: usare sempre le variabili.

## Caratteri
- Interfaccia: carattere di sistema. Nomi di skill, file, versioni e numeri: monospaziato, perché sono identificatori.
- Gerarchia con peso e tono. Niente maiuscoletto spaziato.

## Componenti
- Raggio 3px. Ombre solo su ciò che galleggia (menu, ricerca rapida, avvisi).
- Elenchi e sezioni divisi da righe, non da schede. Selezione con sfondo pieno.
- Etichetta sopra il campo, errore sotto. Stati vuoti che dicono cosa fare.

## Vietati
Emoji, bagliori, sfumature, viola/blu neon, nero o bianco puri, pillole, strisce colorate sul bordo sinistro, riquadri dentro riquadri, un colore per categoria.
