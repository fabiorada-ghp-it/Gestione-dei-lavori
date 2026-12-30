package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func errore(t *testing.T, err error, parte string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), parte) {
		t.Fatalf("atteso errore con %q, ottenuto %v", parte, err)
	}
}

type prova struct {
	*App
	t     *testing.T
	ora   time.Time
	posta []string
}

func (p *prova) cmd(c string, arg any) (any, error) {
	b, err := json.Marshal(arg)
	ok(p.t, err)
	return p.handle(c, b)
}

func (p *prova) fai(c string, arg any) Stato {
	p.t.Helper()
	v, err := p.cmd(c, arg)
	if err != nil {
		p.t.Fatalf("%s: %v", c, err)
	}
	s, _ := v.(Stato)
	return s
}

type m = map[string]any

func nuova(t *testing.T, registrata bool) *prova {
	t.Helper()
	t.Parallel()
	d := t.TempDir()
	a, err := nuovaApp(filepath.Join(d, "cfg"), filepath.Join(d, "dati"))
	ok(t, err)
	p := &prova{App: a, t: t, ora: time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)}
	a.adesso = func() time.Time { return p.ora }
	a.apri = func(string) error { return nil }
	a.invia = func(_ Posta, a, o, c string) error { p.posta = append(p.posta, a+"\n"+c); return nil }
	if registrata {
		p.fai("registra", m{"utente": "Pippo", "email": "pippo@example.com", "password": "segreta-1"})
	}
	return p
}

func TestSenzaAccessoNienteDati(t *testing.T) {
	p := nuova(t, true)
	p.fai("esci", m{})
	for _, c := range []string{"stato", "cliente.salva", "apri", "sfoglia", "param.cartella", "param.tema", "posta.salva", "posta.prova", "account.salva"} {
		_, err := p.cmd(c, m{})
		errore(t, err, "accesso richiesto")
	}
	_, err := p.cmd("registra", m{"utente": "altro", "email": "a@example.com", "password": "12345678"})
	errore(t, err, "esiste già")
}

func TestLoginEBlocco(t *testing.T) {
	p := nuova(t, true)
	p.fai("esci", m{})
	p.fai("entra", m{"utente": "PIPPO@example.com", "password": "segreta-1"})
	p.fai("esci", m{})
	for range maxTentativi {
		_, err := p.cmd("entra", m{"utente": "Pippo", "password": "sbagliata"})
		errore(t, err, "non corretti")
	}
	_, err := p.cmd("entra", m{"utente": "Pippo", "password": "segreta-1"})
	errore(t, err, "troppi tentativi")
	p.ora = p.ora.Add(pausaTentativi + time.Second)
	p.fai("entra", m{"utente": "Pippo", "password": "segreta-1"})
	b, err := os.ReadFile(p.accPath)
	ok(t, err)
	if strings.Contains(string(b), "segreta") {
		t.Fatal("password in chiaro nell'account")
	}
	r, err := leggiAccount(p.accPath)
	ok(t, err)
	if !r.verifica("segreta-1") {
		t.Fatal("account riletto non valido")
	}
}

func TestRecuperoPassword(t *testing.T) {
	p := nuova(t, true)
	_, err := p.cmd("recupera", m{"utente": "Pippo"})
	errore(t, err, "non è configurato")
	s := p.fai("posta.salva", m{"server": "smtp.example.com", "porta": 587, "utente": "io@example.com", "password": "casella-xyz"})
	b, _ := json.Marshal(s)
	f, _ := os.ReadFile(p.accPath)
	if strings.Contains(string(b)+string(f), "casella-xyz") || strings.Contains(string(b), "hash") {
		t.Fatal("segreti esposti")
	}
	pw, err := scopri(p.acc.Posta.Password)
	ok(t, err)
	if string(pw) != "casella-xyz" {
		t.Fatal("password della casella non recuperata")
	}
	// Cambiando server la password salvata non va riusata.
	_, err = p.cmd("posta.salva", m{"server": "altro.example.com", "porta": 587, "utente": "io@example.com"})
	errore(t, err, "password della casella")
	p.fai("esci", m{})

	_, err = p.cmd("recupera", m{"utente": "pluto"})
	errore(t, err, "non corrispondono")
	codice := func() string {
		p.fai("recupera", m{"utente": "pippo"})
		return regexp.MustCompile(`\d{8}`).FindString(p.posta[len(p.posta)-1])
	}
	c := codice()
	if !strings.HasPrefix(p.posta[0], "pippo@example.com") {
		t.Fatal("destinatario errato")
	}
	_, err = p.cmd("recupera", m{"utente": "pippo"})
	errore(t, err, "aspetta")
	p.ora = p.ora.Add(durataCodice + time.Second)
	_, err = p.cmd("reimposta", m{"codice": c, "nuova": "nuovissima"})
	errore(t, err, "scaduto")
	c = codice()
	for range maxTentativi {
		_, err = p.cmd("reimposta", m{"codice": "x", "nuova": "nuovissima"})
		errore(t, err, "non corretto")
	}
	_, err = p.cmd("reimposta", m{"codice": c, "nuova": "nuovissima"})
	errore(t, err, "scaduto")
	p.ora = p.ora.Add(2 * time.Minute)
	c = codice()
	_, err = p.cmd("reimposta", m{"codice": c, "nuova": "corta"})
	errore(t, err, "almeno")
	p.fai("reimposta", m{"codice": c, "nuova": "nuovissima"})
	if !p.dentro || !p.acc.verifica("nuovissima") || p.acc.verifica("segreta-1") || !p.acc.Posta.pronta() {
		t.Fatal("password non cambiata")
	}
	_, err = p.cmd("reimposta", m{"codice": c, "nuova": "riusata-12"})
	errore(t, err, "scaduto")
	// Un invio fallito non impedisce di riprovare subito.
	p.ora = p.ora.Add(2 * time.Minute)
	buona := p.invia
	p.invia = func(Posta, string, string, string) error { return errors.New("rete") }
	_, err = p.cmd("recupera", m{"utente": "pippo"})
	errore(t, err, "rete")
	p.invia = buona
	codice()
}

func TestModificaAccount(t *testing.T) {
	p := nuova(t, true)
	_, err := p.cmd("account.salva", m{"utente": "Topo", "email": "t@example.com", "password": "errata"})
	errore(t, err, "attuale")
	s := p.fai("account.salva", m{"utente": "Topo", "email": "t@example.com", "password": "segreta-1", "nuova": "segreta-2"})
	if s.Utente != "Topo" || !p.acc.verifica("segreta-2") {
		t.Fatal("account non modificato")
	}
}

func conLavoro(p *prova) Stato {
	s := p.fai("cliente.salva", m{"nome": "ACME"})
	return p.fai("lavoro.salva", m{"titolo": "Sito", "descrizione": "Rifare il sito", "clienteId": s.Clienti[0].ID, "statoId": "da-fare", "inizio": "2026-12-01", "fine": "2026-12-20"})
}

func TestLavori(t *testing.T) {
	p := nuova(t, true)
	s := conLavoro(p)
	l := s.Lavori[0]
	if s.Nuovo != l.ID {
		t.Fatal("id del nuovo lavoro mancante")
	}
	base := m{"id": l.ID, "titolo": "Sito", "descrizione": "x", "clienteId": l.ClienteID, "statoId": "da-fare"}
	for k, v := range map[string]string{"titolo": " ", "descrizione": "", "clienteId": "boh", "statoId": "boh", "inizio": "2026-02-30", "id": "boh"} {
		c := m{}
		for a, b := range base {
			c[a] = b
		}
		c[k] = v
		if _, err := p.cmd("lavoro.salva", c); err == nil {
			t.Fatalf("%s=%q accettato", k, v)
		}
	}
	base["inizio"], base["fine"] = "2026-12-02", "2026-12-01"
	_, err := p.cmd("lavoro.salva", base)
	errore(t, err, "precede")

	s = p.fai("nota.salva", m{"lavoroId": l.ID, "testo": "prima"})
	n := s.Lavori[0].Note[0]
	p.ora = p.ora.Add(time.Hour)
	s = p.fai("nota.salva", m{"lavoroId": l.ID, "id": n.ID, "testo": "seconda"})
	if x := s.Lavori[0].Note[0]; x.Testo != "seconda" || x.Quando != n.Quando || x.Modificata == "" {
		t.Fatalf("nota: %+v", x)
	}
	if s = p.fai("lavoro.fissa", m{"id": l.ID, "fissato": true}); !s.Lavori[0].Fissato {
		t.Fatal("lavoro non fissato")
	}
	_, err = p.cmd("lavoro.fissa", m{"id": "boh", "fissato": true})
	errore(t, err, "non trovato")
	// Modificare il lavoro non tocca note, collegamenti e puntina.
	p.fai("collegamento.salva", m{"lavoroId": l.ID, "nome": "Doc", "indirizzo": "www.example.com"})
	base["fine"] = ""
	s = p.fai("lavoro.salva", base)
	if x := s.Lavori[0]; len(x.Note) != 1 || len(x.Collegamenti) != 1 || x.Fine != "" || !x.Fissato {
		t.Fatalf("lavoro: %+v", x)
	}
	if s = p.fai("lavoro.fissa", m{"id": l.ID, "fissato": false}); s.Lavori[0].Fissato {
		t.Fatal("puntina non tolta")
	}
	s = p.fai("lavoro.stato", m{"id": l.ID, "statoId": "chiuso"})
	if s.Lavori[0].Chiuso != "2026-12-30" {
		t.Fatal("data di chiusura mancante")
	}
	s = p.fai("lavoro.stato", m{"id": l.ID, "statoId": "in-corso"})
	if s.Lavori[0].Chiuso != "" {
		t.Fatal("data di chiusura non tolta")
	}
	_, err = p.cmd("cliente.elimina", m{"id": l.ClienteID})
	errore(t, err, "ha 1 lavori")
	p.fai("nota.elimina", m{"lavoroId": l.ID, "id": n.ID})
	p.fai("lavoro.elimina", m{"id": l.ID})
	if s = p.fai("cliente.elimina", m{"id": l.ClienteID}); len(s.Clienti)+len(s.Lavori) != 0 {
		t.Fatal("non eliminati")
	}
}

func TestCollegamentiCliente(t *testing.T) {
	p := nuova(t, true)
	s := conLavoro(p)
	id := s.Clienti[0].ID
	s = p.fai("collegamento.salva", m{"clienteId": id, "nome": "Portale", "indirizzo": "https://example.com", "nota": "utente pippo pw pluto"})
	c := s.Clienti[0].Collegamenti[0]
	p.fai("collegamento.salva", m{"clienteId": id, "id": c.ID, "nome": "Portale 2", "indirizzo": `\\server\cond`})
	s = p.fai("cliente.salva", m{"id": id, "nome": "ACME spa"})
	if x := s.Clienti[0]; x.Nome != "ACME spa" || len(x.Collegamenti) != 1 || x.Collegamenti[0].Nome != "Portale 2" {
		t.Fatalf("%+v", x)
	}
	_, err := p.cmd("cliente.salva", m{"nome": "acme SPA"})
	errore(t, err, "esiste già")
	if s = p.fai("collegamento.elimina", m{"clienteId": id, "id": c.ID}); len(s.Clienti[0].Collegamenti) != 0 {
		t.Fatal("collegamento non eliminato")
	}
}

func TestStatiEFiltri(t *testing.T) {
	p := nuova(t, true)
	s := conLavoro(p)
	if len(s.Stati) != 5 || len(s.Filtri) != 2 {
		t.Fatal("valori iniziali")
	}
	_, err := p.cmd("stato.elimina", m{"id": "da-fare"})
	errore(t, err, "in uso")
	s = p.fai("stato.elimina", m{"id": "da-fare", "verso": "chiuso"})
	if s.Lavori[0].StatoID != "chiuso" || s.Lavori[0].Chiuso == "" {
		t.Fatal("lavoro non spostato")
	}
	s = p.fai("stato.salva", m{"id": "chiuso", "nome": "Finito", "colore": "#112233", "concluso": false})
	if s.Lavori[0].Chiuso != "" {
		t.Fatal("chiusura non riallineata")
	}
	s = p.fai("stato.sposta", m{"id": "chiuso", "passo": -1})
	if s.Stati[2].ID != "chiuso" {
		t.Fatal("ordine")
	}
	p.fai("filtro.salva", m{"nome": "Solo sospesi", "stati": []string{"sospeso"}})
	_, err = p.cmd("stato.elimina", m{"id": "sospeso"})
	errore(t, err, "Solo sospesi")
	s = p.fai("filtro.salva", m{"nome": "solo SOSPESI", "stati": []string{"sospeso", "in-corso"}, "clienteId": s.Clienti[0].ID})
	if len(s.Filtri) != 3 {
		t.Fatal("filtro duplicato")
	}
	s = p.fai("stato.elimina", m{"id": "sospeso"})
	for _, f := range s.Filtri {
		if len(f.Stati) != 1 {
			t.Fatalf("filtro non aggiornato: %+v", f)
		}
	}
	p.fai("filtro.elimina", m{"id": s.Filtri[2].ID})
}

func TestNormalizza(t *testing.T) {
	t.Parallel()
	for in, fuori := range map[string]string{
		"www.example.com/a?b=1": "https://www.example.com/a?b=1", "http://10.0.0.1:8080/x": "http://10.0.0.1:8080/x",
		"localhost:3000": "https://localhost:3000", `"C:\Lavori\Uno due"`: `C:\Lavori\Uno due`, "c:/x/../y": `c:\y`,
		`\\server\cartella\a`: `\\server\cartella\a`,
	} {
		if g, _, err := normalizza(in); err != nil || g != fuori {
			t.Errorf("%q: %q %v", in, g, err)
		}
	}
	for _, in := range []string{"", "javascript:alert(1)", "file:///C:/x", "ms-settings:", "calc.exe /x y", "ftp://a.it", "cartella\\x", "C:x", `\\.\COM1`, "https://", "C:\\a\nb"} {
		if g, _, err := normalizza(in); err == nil {
			t.Errorf("%q accettato come %q", in, g)
		}
	}
	errore(t, apri(filepath.Join(t.TempDir(), "manca")), "non raggiungibile")
}

func TestFileDanneggiatoNonSovrascritto(t *testing.T) {
	p := nuova(t, true)
	conLavoro(p)
	f := filepath.Join(p.dir(), fLavori)
	ok(t, os.WriteFile(f, []byte("{rotto"), 0o600))
	if s := p.fai("stato", m{}); !strings.Contains(s.Errore, "danneggiato") {
		t.Fatal("errore non segnalato")
	}
	_, err := p.cmd("cliente.salva", m{"nome": "Altro"})
	errore(t, err, "danneggiato")
	if b, _ := os.ReadFile(f); string(b) != "{rotto" {
		t.Fatal("file sovrascritto")
	}
}

func TestCambiaCartella(t *testing.T) {
	p := nuova(t, true)
	conLavoro(p)
	n := t.TempDir()
	p.scegli = func(string, string) (string, error) { return n, nil }
	if s := p.fai("param.cartella", m{}); s.Cartella != n || len(s.Lavori) != 1 {
		t.Fatal("archivio non copiato")
	}
}

// Un piccolo server SMTP locale controlla il messaggio realmente spedito.
func TestInviaEmail(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "localhost:0")
	ok(t, err)
	defer ln.Close()
	fatto := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
		w := func(s string) { _, _ = c.Write([]byte(s + "\r\n")) }
		w("220 prova")
		var tutto strings.Builder
		corpo := false
		for r := bufio.NewScanner(c); r.Scan(); {
			l := r.Text()
			tutto.WriteString(l + "\n")
			switch {
			case corpo:
				if l == "." {
					corpo = false
					w("250 ok")
				}
			case strings.HasPrefix(l, "EHLO"):
				w("250-prova\r\n250 AUTH PLAIN")
			case strings.HasPrefix(l, "AUTH"):
				w("235 ok")
			case l == "DATA":
				corpo = true
				w("354 vai")
			case l == "QUIT":
				w("221 ciao")
				fatto <- tutto.String()
				return
			default:
				w("250 ok")
			}
		}
	}()
	pw, err := proteggi([]byte("x"))
	ok(t, err)
	ok(t, inviaEmail(Posta{"localhost", ln.Addr().(*net.TCPAddr).Port, "io@example.com", pw}, "tu@example.com", "Oggetto è", "corpo 12345678\r\n"))
	select {
	case s := <-fatto:
		for _, x := range []string{"MAIL FROM:<io@example.com>", "RCPT TO:<tu@example.com>", "Subject: =?utf-8?q?", "corpo 12345678"} {
			if !strings.Contains(s, x) {
				t.Errorf("manca %q in:\n%s", x, s)
			}
		}
	case <-time.After(10 * time.Second):
		t.Fatal("messaggio non ricevuto")
	}
}

func TestErrorePasswordGoogle(t *testing.T) {
	p := nuova(t, true)
	g := &textproto.Error{Code: 534, Msg: "5.7.9 Application-specific password required. - gsmtp"}
	e := erroreAccesso("smtp.gmail.com", g)
	errore(t, e, "apppasswords")
	errore(t, e, "5.7.9")
	for _, x := range []error{erroreAccesso("smtp.example.com", &textproto.Error{Code: 535, Msg: "no"}), erroreAccesso("smtp.gmail.com", errors.New("EOF"))} {
		if errors.As(x, new(errPasswordApp)) {
			t.Fatal("istruzioni Google fuori luogo")
		}
	}
	p.acc.Posta = Posta{Server: "smtp.gmail.com", Password: []byte("x")}
	p.invia = func(Posta, string, string, string) error { return e }
	_, err := p.cmd("posta.prova", m{})
	errore(t, err, "apppasswords")
	_, err = p.cmd("recupera", m{"utente": "pippo"})
	errore(t, err, p.accPath)
}

func TestVistaEFiltriDiColonna(t *testing.T) {
	p := nuova(t, true)
	p.fai("param.vista", m{"colonne": []string{"cliente", "titolo"}, "ordina": "cliente", "decrescente": true})
	p.fai("param.tema", "dark")
	a, err := nuovaApp(filepath.Dir(p.cfgPath), p.predefinita)
	ok(t, err)
	if v := a.cfg.Vista; len(v.Colonne) != 2 || v.Ordina != "cliente" || !v.Decrescente {
		t.Fatalf("vista non conservata: %+v", v)
	}
	for _, v := range []m{{"colonne": []string{"boh"}}, {"colonne": []string{"note", "note"}}, {"ordina": "boh"}} {
		_, err := p.cmd("param.vista", v)
		errore(t, err, "colonna")
	}
	s := p.fai("filtro.salva", m{"nome": "Col", "colonne": m{"cliente": " ast ", "note": " "}})
	if c := s.Filtri[2].Colonne; len(c) != 1 || c["cliente"] != "ast" {
		t.Fatalf("filtro di colonna: %v", c)
	}
	_, err = p.cmd("filtro.salva", m{"nome": "Col", "colonne": m{"boh": "x"}})
	errore(t, err, "colonna")
}
