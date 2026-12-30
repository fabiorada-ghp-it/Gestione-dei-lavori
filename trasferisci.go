package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ncruces/zenity"
)

const (
	tipoParametri = "gestione-lavori-parametri"
	segnoHome     = "%USERPROFILE%"
)

// fileParametri è l'esportazione: il contenuto è cifrato con la password scelta.
type fileParametri struct {
	Tipo     string `json:"tipo"`
	Versione int    `json:"versione"`
	Giri     int    `json:"giri"`
	Sale     []byte `json:"sale"`
	Nonce    []byte `json:"nonce"`
	Dati     []byte `json:"dati"`
}

type parametri struct {
	Config        Config  `json:"config"`
	Account       Account `json:"account"`
	PasswordPosta string  `json:"passwordPosta"` // DPAPI vale solo su un PC: qui viaggia dentro la cifratura del file
}

func cifrario(password string, sale []byte, giri int) (cipher.AEAD, error) {
	k, err := pbkdf2.Key(sha256.New, password, sale, giri, 32)
	if err != nil {
		return nil, err
	}
	b, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func chiudiParametri(p parametri, password string) ([]byte, error) {
	if len([]rune(password)) < minPassword {
		return nil, fmt.Errorf("la password del file deve avere almeno %d caratteri", minPassword)
	}
	b, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	f := fileParametri{Tipo: tipoParametri, Versione: 1, Giri: giriPassword, Sale: make([]byte, 16), Nonce: make([]byte, 12)}
	_, _ = rand.Read(f.Sale)
	_, _ = rand.Read(f.Nonce)
	c, err := cifrario(password, f.Sale, f.Giri)
	if err != nil {
		return nil, err
	}
	f.Dati = c.Seal(nil, f.Nonce, b, nil)
	return json.MarshalIndent(f, "", "  ")
}

func apriParametri(b []byte, password string) (p parametri, err error) {
	var f fileParametri
	if json.Unmarshal(b, &f) != nil || f.Tipo != tipoParametri {
		return p, errors.New("non è un file di parametri di questo programma")
	}
	if f.Versione != 1 || f.Giri < 1 || f.Giri > 10_000_000 || len(f.Nonce) != 12 {
		return p, errors.New("file di parametri danneggiato o di una versione non supportata")
	}
	c, err := cifrario(password, f.Sale, f.Giri)
	if err != nil {
		return p, err
	}
	d, err := c.Open(nil, f.Nonce, f.Dati, nil)
	if err != nil {
		return p, errors.New("password del file errata, oppure file danneggiato")
	}
	return p, json.Unmarshal(d, &p)
}

func scegliFile(salva bool) (string, error) {
	filtro := zenity.FileFilters{{Name: "Parametri di Gestione dei lavori", Patterns: []string{"*.json"}}}
	if salva {
		return zenity.SelectFileSave(zenity.Title("Esporta parametri"), zenity.ConfirmOverwrite(), zenity.Filename(tipoParametri+".json"), filtro)
	}
	return zenity.SelectFile(zenity.Title("Importa parametri"), filtro)
}

type esitoFile struct {
	File   string `json:"file"` // vuoto = annullato
	Avviso string `json:"avviso,omitempty"`
}

func (a *App) esporta(password string) (any, error) {
	a.mu.Lock()
	p := parametri{Config: a.cfg, Account: *a.acc}
	a.mu.Unlock()
	if p.Account.Posta.pronta() {
		b, err := scopri(p.Account.Posta.Password)
		if err != nil {
			return nil, fmt.Errorf("password della casella non leggibile, reinseriscila prima di esportare: %w", err)
		}
		p.PasswordPosta = string(b)
	}
	p.Account.Posta.Password = nil
	// Il nome utente di Windows può cambiare da un PC all'altro.
	if r, err := filepath.Rel(a.home, p.Config.Cartella); err == nil && p.Config.Cartella != "" && filepath.IsLocal(r) {
		p.Config.Cartella = filepath.Join(segnoHome, r)
	}
	b, err := chiudiParametri(p, password)
	if err != nil {
		return nil, err
	}
	f, err := a.scegliFile(true)
	if errors.Is(err, zenity.ErrCanceled) {
		return esitoFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(filepath.Ext(f), ".json") {
		f += ".json"
		if _, err := os.Stat(f); err == nil { // la conferma di Windows riguardava l'altro nome
			return nil, fmt.Errorf("esiste già %s: scegli un altro nome", f)
		}
	}
	if err := os.WriteFile(f, b, 0o600); err != nil {
		return nil, err
	}
	return esitoFile{File: f}, nil
}

// importa sostituisce accesso, casella e preferenze. Senza accesso è permesso
// solo se non c'è ancora un utente: altrimenti scavalcherebbe il login.
func (a *App) importa(password string) (any, error) {
	permesso := func() error {
		if a.acc != nil && !a.dentro {
			return errors.New("accesso richiesto")
		}
		return nil
	}
	a.mu.Lock()
	err := permesso()
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	f, err := a.scegliFile(false)
	if errors.Is(err, zenity.ErrCanceled) {
		return esitoFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, err
	}
	p, err := apriParametri(b, password)
	if err != nil {
		return nil, err
	}
	if !p.Account.completo() {
		return nil, errors.New("il file non contiene un accesso valido")
	}
	if p.PasswordPosta != "" {
		if p.Account.Posta.Password, err = proteggi([]byte(p.PasswordPosta)); err != nil {
			return nil, err
		}
		if err := p.Account.Posta.valida(); err != nil {
			return nil, err
		}
	}
	if err := p.Config.valida(); err != nil {
		return nil, err
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if err := permesso(); err != nil {
		return nil, err
	}
	e := esitoFile{File: f}
	if c := p.Config.Cartella; c != "" {
		if r, ok := strings.CutPrefix(c, segnoHome); ok {
			c = filepath.Join(a.home, r)
		}
		p.Config.Cartella = c
		if !contieneArchivio(c) {
			p.Config.Cartella = a.cfg.Cartella
			e.Avviso = "La cartella dei dati indicata nel file non esiste o è vuota su questo PC:\n" + c + "\n\nIl programma usa per ora:\n" + a.dir() + "\n\nQuando la cartella giusta è disponibile, sceglila in Parametri → Cambia cartella."
		}
	} else {
		p.Config.Cartella = a.cfg.Cartella
	}
	if err := a.salvaAccount(p.Account); err != nil {
		return nil, err
	}
	a.rec = nil
	return e, a.salvaConfig(p.Config)
}
