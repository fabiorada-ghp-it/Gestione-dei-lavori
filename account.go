package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	giriPassword   = 600_000
	minPassword    = 8
	maxTentativi   = 5
	pausaTentativi = 30 * time.Second
	durataCodice   = 15 * time.Minute
	pausaCodice    = time.Minute
)

// Account sta in account.json, sul PC e fuori dalla cartella dei dati.
type Account struct {
	Utente string `json:"utente"`
	Email  string `json:"email"`
	Sale   []byte `json:"sale"`
	Hash   []byte `json:"hash"`
	Giri   int    `json:"giri"`
	Posta  Posta  `json:"posta"`
}

func (c *Account) imposta(password string) error {
	if len([]rune(password)) < minPassword {
		return fmt.Errorf("la password deve avere almeno %d caratteri", minPassword)
	}
	c.Sale, c.Giri = make([]byte, 16), giriPassword
	_, _ = rand.Read(c.Sale)
	var err error
	c.Hash, err = pbkdf2.Key(sha256.New, password, c.Sale, c.Giri, 32)
	return err
}

func (c *Account) verifica(password string) bool {
	h, err := pbkdf2.Key(sha256.New, password, c.Sale, c.Giri, 32)
	return err == nil && subtle.ConstantTimeCompare(h, c.Hash) == 1
}

func (c *Account) identita(utente, email string) error {
	utente, err := testo(utente, "Utente", 60, true)
	if err != nil {
		return err
	}
	email = strings.TrimSpace(email)
	if m, err := mail.ParseAddress(email); err != nil || m.Address != email {
		return errors.New("email non valida")
	}
	c.Utente, c.Email = utente, email
	return nil
}

func (c *Account) corrisponde(chi string) bool {
	chi = strings.TrimSpace(chi)
	return strings.EqualFold(chi, c.Utente) || strings.EqualFold(chi, c.Email)
}

func (c *Account) completo() bool {
	return c.Utente != "" && strings.Contains(c.Email, "@") && len(c.Hash) > 0 && len(c.Sale) > 0 && c.Giri > 0
}

func leggiAccount(path string) (*Account, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Account
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("account non leggibile (%s): %w", path, err)
	}
	if !c.completo() {
		return nil, fmt.Errorf("account non leggibile (%s)", path)
	}
	return &c, nil
}

func (a *App) salvaAccount(c Account) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.accPath), 0o700); err != nil {
		return err
	}
	if err := scrivi(a.accPath, b); err != nil {
		return err
	}
	// La copia conterrebbe la password precedente: qui non serve.
	_ = os.Remove(a.accPath + ".bak")
	a.acc = &c
	return nil
}

// recupero è il codice inviato per email; vive solo in memoria.
type recupero struct {
	codice    string
	scade     time.Time
	inviato   time.Time
	tentativi int
}

type Sessione struct {
	Registrato bool   `json:"registrato"`
	Dentro     bool   `json:"dentro"`
	Tema       string `json:"tema"`
}

func (a *App) sessione() Sessione { return Sessione{a.acc != nil, a.dentro, a.cfg.Tema} }

type argAccesso struct {
	Utente, Email, Password, Nuova, Codice string
}

// accesso gestisce i comandi disponibili prima del login; ok è false se cmd non è tra questi.
func (a *App) accesso(cmd string, arg json.RawMessage) (v any, ok bool, err error) {
	var in argAccesso
	switch cmd {
	case "sessione", "registra", "entra", "esci", "recupera", "reimposta":
		if err := json.Unmarshal(arg, &in); err != nil {
			return nil, true, err
		}
	default:
		return nil, false, nil
	}
	if cmd == "recupera" { // invia posta: gestisce da sé il blocco
		v, err = a.recupera(in.Utente)
		return v, true, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch cmd {
	case "registra":
		if a.acc != nil {
			return nil, true, errors.New("esiste già un utente")
		}
		var c Account
		if err := c.identita(in.Utente, in.Email); err != nil {
			return nil, true, err
		}
		if err := c.imposta(in.Password); err != nil {
			return nil, true, err
		}
		if err := a.salvaAccount(c); err != nil {
			return nil, true, err
		}
		a.dentro = true
	case "entra":
		if err := a.entra(in.Utente, in.Password); err != nil {
			return nil, true, err
		}
	case "esci":
		a.dentro = false
	case "reimposta":
		if err := a.reimposta(in.Codice, in.Nuova); err != nil {
			return nil, true, err
		}
	}
	return a.sessione(), true, nil
}

func (a *App) entra(utente, password string) error {
	if a.acc == nil {
		return errors.New("nessun utente registrato")
	}
	if d := a.bloccoFino.Sub(a.adesso()); d > 0 {
		return fmt.Errorf("troppi tentativi: riprova tra %d secondi", int(d.Seconds())+1)
	}
	giusta := a.acc.verifica(password)
	if !giusta || !a.acc.corrisponde(utente) {
		if a.errori++; a.errori >= maxTentativi {
			a.errori, a.bloccoFino = 0, a.adesso().Add(pausaTentativi)
		}
		return errors.New("utente o password non corretti")
	}
	a.errori, a.dentro = 0, true
	return nil
}

func (a *App) recupera(chi string) (any, error) {
	a.mu.Lock()
	if a.acc == nil || !a.acc.corrisponde(chi) {
		a.mu.Unlock()
		return nil, errors.New("utente o email non corrispondono all'account registrato")
	}
	if !a.acc.Posta.pronta() {
		a.mu.Unlock()
		return nil, errors.New("l'invio delle email non è configurato, quindi il codice non può essere spedito. Vedi “Password dimenticata” nel README")
	}
	if a.rec != nil && a.adesso().Before(a.rec.inviato.Add(pausaCodice)) {
		a.mu.Unlock()
		return nil, errors.New("codice già richiesto: aspetta un minuto prima di chiederne un altro")
	}
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		a.mu.Unlock()
		return nil, err
	}
	r := &recupero{codice: fmt.Sprintf("%08d", n), inviato: a.adesso(), scade: a.adesso().Add(durataCodice)}
	a.rec = r
	posta, email, utente := a.acc.Posta, a.acc.Email, a.acc.Utente
	a.mu.Unlock()

	err = a.invia(posta, email, "Codice per cambiare la password", fmt.Sprintf(
		"Ciao %s,\r\n\r\nil codice per scegliere una nuova password in %s è:\r\n\r\n    %s\r\n\r\nVale 15 minuti e finché il programma resta aperto. Se non lo hai chiesto tu, ignora questa email.\r\n", utente, titolo, r.codice))
	if err != nil {
		a.mu.Lock()
		if a.rec == r {
			a.rec = nil
		}
		a.mu.Unlock()
		// Da qui i Parametri non sono raggiungibili: si indica l'altra strada.
		if errors.As(err, new(errPasswordApp)) {
			return nil, fmt.Errorf(`Il codice non è stato inviato: Google ha rifiutato la password della casella configurata nei Parametri.

Se ricordi la password del programma, entra e correggi la casella in Parametri.

Altrimenti ricrea l'accesso (i lavori restano)
1. Chiudi il programma.
2. Elimina il file %s
3. Riapri il programma e crea di nuovo utente, email e password.`, a.accPath)
		}
		return nil, fmt.Errorf("invio dell'email non riuscito: %w", err)
	}
	return map[string]string{"email": maschera(email)}, nil
}

func maschera(e string) string {
	i := strings.LastIndex(e, "@")
	r := []rune(e[:i])
	return string(r[:1]) + "•••" + e[i:]
}

func (a *App) reimposta(codice, nuova string) error {
	r := a.rec
	if a.acc == nil || r == nil || a.adesso().After(r.scade) {
		a.rec = nil
		return errors.New("codice scaduto: chiedine uno nuovo")
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(codice)), []byte(r.codice)) != 1 {
		if r.tentativi++; r.tentativi >= maxTentativi {
			r.scade = time.Time{} // inutilizzabile, ma resta la pausa prima del prossimo invio
		}
		return errors.New("codice non corretto")
	}
	c := *a.acc
	if err := c.imposta(nuova); err != nil {
		return err
	}
	if err := a.salvaAccount(c); err != nil {
		return err
	}
	a.rec, a.errori, a.bloccoFino, a.dentro = nil, 0, time.Time{}, true
	return nil
}

// modificaAccount cambia utente, email e, se indicata, la password.
func (a *App) modificaAccount(in argAccesso) error {
	if !a.acc.verifica(in.Password) {
		return errors.New("la password attuale non è corretta")
	}
	c := *a.acc
	if err := c.identita(in.Utente, in.Email); err != nil {
		return err
	}
	if in.Nuova != "" {
		if err := c.imposta(in.Nuova); err != nil {
			return err
		}
	}
	return a.salvaAccount(c)
}
