# Gestione dei lavori

Programma Windows (Go + WebView2) per gestire i lavori dei clienti.

- **Lavori**: titolo, descrizione, cliente, stato, date di inizio e di fine prevista, diario di note con data e ora. Lo stato si cambia anche dall'elenco. I lavori non conclusi oltre la data di fine sono segnati in ritardo.
- **Elenco**: clic sul titolo di una colonna per ordinare, trascinamento (o Alt+frecce) per spostarla, casella sotto il titolo per filtrarla. Ordine e posizione restano salvati sul PC.
- **Puntina**: un clic sulla puntina a inizio riga (o su *Fissa in alto* nella scheda) tiene il lavoro in cima agli elenchi, qualunque sia l'ordinamento; un altro clic la toglie. I filtri valgono anche per i lavori fissati.
- **Filtri**: per stato (solo questi / tutti tranne questi), cliente, testo e colonna; si salvano con un nome. Già pronti: *Attivi* (vista all'avvio) e *Chiusi*.
- **Clienti**: note, collegamenti e lavori. I collegamenti del cliente compaiono in tutti i suoi lavori; ogni lavoro può averne altri.
- **Collegamenti**: siti http/https, cartelle locali o di rete, con nota libera. Un clic li apre. Il percorso di un file mostra il file in Esplora file, senza eseguirlo.
- **Stati**: si aggiungono, rinominano, colorano, riordinano ed eliminano. Gli stati segnati come "concluso" registrano la data di chiusura.

## Accesso

Al primo avvio si creano utente, password ed email. Per ricevere il codice di recupero bisogna configurare in **Parametri** la casella da cui spedirlo (server SMTP) e provarla con *Invia email di prova*.

Il login protegge il programma, non i file: clienti, note ed eventuali password scritte nelle note sono **in chiaro** nella cartella dei dati.

### Password dimenticata

*Password dimenticata?* nella schermata di accesso invia un codice all'email registrata, valido 15 minuti. Se l'invio non è configurato o non funziona: chiudere il programma, eliminare `%APPDATA%\gestione-lavori\account.json` e riaprirlo per creare un nuovo accesso. I lavori restano.

## Dati

File JSON nella cartella scelta in Parametri (predefinita: `dati` accanto all'exe se esiste, altrimenti `%USERPROFILE%\Gestione-Lavori-Dati`): `clienti.json`, `lavori.json`, `stati.json`, `filtri.json`. Di ognuno resta la versione precedente in `.bak`. Un file danneggiato viene segnalato e mai sovrascritto.

Accesso, casella di posta e tema restano sul PC, in `%APPDATA%\gestione-lavori`. La password di accesso è salvata solo come hash; quella della casella è cifrata da Windows.

### Usarlo su un altro PC

Copiare l'exe, creare l'accesso e scegliere in Parametri la stessa cartella dei dati (sincronizzata o di rete). La casella di posta va configurata di nuovo. Non c'è gestione dei conflitti: evitare di modificare i dati da due PC nello stesso momento. Le cartelle locali collegate (`C:\…`) si aprono solo se esistono anche lì.

In alternativa, in Parametri **Esporta…** salva accesso, casella, cartella, tema e colonne in un file cifrato con una password a scelta. Sull'altro PC si importa dalla schermata del primo avvio o da Parametri. Il file non contiene i lavori; se la sua password si dimentica, non è recuperabile.

## Compilazione

    go test ./...
    go build -trimpath -ldflags "-H windowsgui" -o dist/gestione-lavori.exe .

Icona, nome del prodotto e versione stanno in `icona_windows_amd64.syso`; dopo aver modificato `versioninfo.json` si ricrea con:

    go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 -64 -icon icona/app.ico -o icona_windows_amd64.syso versioninfo.json
