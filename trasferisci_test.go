package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ncruces/zenity"
)

func TestEsportaImporta(t *testing.T) {
	p := nuova(t, true)
	p.home = t.TempDir()
	dati := filepath.Join(p.home, "OneDrive", "Dati")
	ok(t, os.MkdirAll(dati, 0o700))
	p.scegli = func(string, string) (string, error) { return dati, nil }
	conLavoro(p)
	p.fai("param.cartella", m{})
	p.fai("param.vista", m{"colonne": []string{"note"}, "ordina": "note"})
	p.fai("posta.salva", m{"server": "smtp.gmail.com", "porta": 587, "utente": "io@example.com", "password": "casella-xyz"})
	f := filepath.Join(t.TempDir(), "par")
	p.scegliFile = func(bool) (string, error) { return f, nil }
	_, err := p.cmd("param.esporta", m{"password": "corta"})
	errore(t, err, "almeno")
	p.fai("param.esporta", m{"password": "file-segreto"})
	f += ".json"
	b, err := os.ReadFile(f)
	ok(t, err)
	for _, s := range []string{"casella-xyz", "example.com", "Pippo", "OneDrive"} {
		if strings.Contains(string(b), s) {
			t.Fatalf("%s leggibile nel file", s)
		}
	}
	p.fai("esci", m{})
	for _, c := range []string{"param.esporta", "param.importa"} { // non deve scavalcare il login
		_, err = p.cmd(c, m{"password": "file-segreto"})
		errore(t, err, "accesso richiesto")
	}

	altroPC := func(home string) *App {
		d := t.TempDir()
		a, err := nuovaApp(filepath.Join(d, "cfg"), filepath.Join(d, "dati"))
		ok(t, err)
		a.home, a.scegliFile = home, func(bool) (string, error) { return f, nil }
		return a
	}
	a := altroPC(p.home)
	_, err = a.handle("param.importa", []byte(`{"password":"sbagliata"}`))
	errore(t, err, "errata")
	if a.acc != nil {
		t.Fatal("importato con password errata")
	}
	v, err := a.handle("param.importa", []byte(`{"password":"file-segreto"}`))
	ok(t, err)
	if v.(esitoFile).Avviso != "" || a.dir() != dati || a.cfg.Vista.Ordina != "note" || a.dentro {
		t.Fatalf("%+v %+v", v, a.cfg)
	}
	pw, err := scopri(a.acc.Posta.Password)
	ok(t, err)
	if string(pw) != "casella-xyz" || a.entra("pippo", "segreta-1") != nil {
		t.Fatal("accesso o casella non importati")
	}
	// Cartella assente sull'altro PC: resta quella di prima, con un avviso.
	a = altroPC(t.TempDir())
	v, err = a.handle("param.importa", []byte(`{"password":"file-segreto"}`))
	ok(t, err)
	if v.(esitoFile).Avviso == "" || a.dir() != a.predefinita || a.acc == nil {
		t.Fatalf("%+v", v)
	}
	a = altroPC(t.TempDir())
	a.scegliFile = func(bool) (string, error) { return "", zenity.ErrCanceled }
	if v, err = a.handle("param.importa", []byte(`{}`)); err != nil || v.(esitoFile).File != "" {
		t.Fatal("annullamento", v, err)
	}
	a.scegliFile = func(bool) (string, error) { return p.accPath, nil }
	_, err = a.handle("param.importa", []byte(`{}`))
	errore(t, err, "non è un file")
}
