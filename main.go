package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	webview "github.com/jchv/go-webview2"
	"github.com/ncruces/zenity"
)

const (
	titolo  = "Gestione dei lavori"
	idIcona = 1 // gruppo di icone in icona_windows_amd64.syso
)

//go:embed ui/index.html
var indexHTML string

//go:embed logo.png
var logo []byte

// Config resta sul PC; i dati stanno nella cartella scelta.
type Config struct {
	Cartella string `json:"cartella"` // vuota = predefinita
	Tema     string `json:"tema"`     // "light", "dark" o vuoto: come Windows
	Vista    Vista  `json:"vista"`
}

// Vista è l'aspetto dell'elenco dei lavori su questo PC.
type Vista struct {
	Colonne     []string `json:"colonne"` // ordine; vuoto = iniziale
	Ordina      string   `json:"ordina"`  // colonna; vuoto = fine prevista
	Decrescente bool     `json:"decrescente"`
}

func (v Vista) valida() error {
	viste := map[string]bool{}
	for _, c := range v.Colonne {
		if viste[c] || !slices.Contains(colonneLavori, c) {
			return errColonna
		}
		viste[c] = true
	}
	if v.Ordina != "" && !slices.Contains(colonneLavori, v.Ordina) {
		return errColonna
	}
	return nil
}

func (c Config) valida() error {
	if c.Tema != "" && c.Tema != "light" && c.Tema != "dark" {
		return errors.New("tema non valido")
	}
	return c.Vista.valida()
}

type App struct {
	mu          sync.Mutex
	cfg         Config
	cfgPath     string
	predefinita string
	adesso      func() time.Time
	scegli      func(titolo, da string) (string, error)
	scegliFile  func(salva bool) (string, error)
	home        string
	apri        func(string) error
	invia       func(p Posta, a, oggetto, corpo string) error

	accPath    string
	acc        *Account // nil finché non ci si registra
	dentro     bool
	errori     int
	bloccoFino time.Time
	rec        *recupero
}

func nuovaApp(cfgDir, predefinita string) (*App, error) {
	a := &App{cfgPath: filepath.Join(cfgDir, "config.json"), accPath: filepath.Join(cfgDir, "account.json"),
		predefinita: predefinita, adesso: time.Now, apri: apri, invia: inviaEmail, scegliFile: scegliFile}
	a.home, _ = os.UserHomeDir()
	a.scegli = func(t, da string) (string, error) {
		return zenity.SelectFile(zenity.Title(t), zenity.Directory(), zenity.Filename(da+string(filepath.Separator)))
	}
	b, err := os.ReadFile(a.cfgPath)
	if err == nil {
		if err = json.Unmarshal(b, &a.cfg); err == nil {
			err = a.cfg.valida()
		}
		if err != nil {
			return nil, fmt.Errorf("configurazione non valida (%s): %w", a.cfgPath, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if a.acc, err = leggiAccount(a.accPath); err != nil {
		return nil, err
	}
	if a.cfg.Cartella == "" {
		if err := os.MkdirAll(predefinita, 0o700); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *App) dir() string {
	if a.cfg.Cartella != "" {
		return a.cfg.Cartella
	}
	return a.predefinita
}

func (a *App) oggi() string { return a.adesso().Format(formatoData) }

func (a *App) salvaConfig(c Config) error {
	if err := c.valida(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(a.cfgPath), 0o700); err != nil {
		return err
	}
	if err := scrivi(a.cfgPath, b); err != nil {
		return err
	}
	a.cfg = c
	return nil
}

// Stato è ciò che vede l'interfaccia: mai hash o password dell'account.
type Stato struct {
	*Dati
	Tema        string `json:"tema"`
	Vista       Vista  `json:"vista"`
	Cartella    string `json:"cartella"`
	Oggi        string `json:"oggi"`
	Utente      string `json:"utente"`
	Email       string `json:"email"`
	PostaServer string `json:"postaServer"`
	PostaPorta  int    `json:"postaPorta"`
	PostaUtente string `json:"postaUtente"`
	PostaPronta bool   `json:"postaPronta"`
	Nuovo       string `json:"nuovo,omitempty"` // id del lavoro appena salvato
	Errore      string `json:"errore"`          // archivio non leggibile: si possono solo cambiare i parametri
}

func (a *App) stato() Stato {
	d, err := carica(a.dir())
	s := Stato{Dati: d, Tema: a.cfg.Tema, Vista: a.cfg.Vista, Cartella: a.dir(), Oggi: a.oggi(), Utente: a.acc.Utente, Email: a.acc.Email,
		PostaServer: a.acc.Posta.Server, PostaPorta: a.acc.Posta.Porta, PostaUtente: a.acc.Posta.Utente, PostaPronta: a.acc.Posta.pronta()}
	if err != nil {
		s.Dati, s.Errore = &Dati{}, err.Error()
	}
	return s
}

// handle esegue un comando dell'interfaccia. I dati vengono riletti ogni volta,
// così si vedono le modifiche arrivate da una cartella sincronizzata.
func (a *App) handle(cmd string, arg json.RawMessage) (any, error) {
	if v, ok, err := a.accesso(cmd, arg); ok {
		return v, err
	}
	var chiave struct{ Password string }
	if cmd == "param.importa" || cmd == "param.esporta" {
		if err := json.Unmarshal(arg, &chiave); err != nil {
			return nil, err
		}
	}
	if cmd == "param.importa" { // controlla da sé se è permesso
		return a.importa(chiave.Password)
	}
	a.mu.Lock()
	dentro := a.dentro
	a.mu.Unlock()
	if !dentro {
		return nil, errors.New("accesso richiesto")
	}
	// Comandi che possono durare a lungo: non tengono il blocco.
	switch cmd {
	case "param.cartella":
		return a.cambiaCartella()
	case "param.esporta":
		return a.esporta(chiave.Password)
	case "sfoglia":
		p, err := a.scegli("Scegli la cartella da collegare", a.home)
		if errors.Is(err, zenity.ErrCanceled) {
			return "", nil
		}
		return p, err
	case "apri":
		var s string
		if err := json.Unmarshal(arg, &s); err != nil {
			return nil, err
		}
		return nil, a.apri(s)
	case "posta.prova":
		a.mu.Lock()
		p, email := a.acc.Posta, a.acc.Email
		a.mu.Unlock()
		if !p.pronta() {
			return nil, errors.New("configura prima la casella di posta")
		}
		return nil, a.invia(p, email, "Email di prova", "L'invio delle email funziona: potrai recuperare la password.\r\n")
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	switch cmd {
	case "stato":
		return a.stato(), nil
	case "param.tema":
		c := a.cfg
		if err := json.Unmarshal(arg, &c.Tema); err != nil {
			return nil, err
		}
		if err := a.salvaConfig(c); err != nil {
			return nil, err
		}
		return a.stato(), nil
	case "param.vista":
		c := a.cfg
		c.Vista = Vista{}
		if err := json.Unmarshal(arg, &c.Vista); err != nil {
			return nil, err
		}
		if err := a.salvaConfig(c); err != nil {
			return nil, err
		}
		return a.stato(), nil
	case "account.salva":
		var in argAccesso
		if err := json.Unmarshal(arg, &in); err != nil {
			return nil, err
		}
		if err := a.modificaAccount(in); err != nil {
			return nil, err
		}
		return a.stato(), nil
	case "posta.salva":
		if err := a.salvaPosta(arg); err != nil {
			return nil, err
		}
		return a.stato(), nil
	}

	d, err := carica(a.dir())
	if err != nil {
		return nil, err
	}
	file, nuovo, err := a.modifica(d, cmd, arg)
	if err != nil {
		return nil, err
	}
	if err := d.salva(a.dir(), file...); err != nil {
		return nil, err
	}
	s := a.stato()
	s.Nuovo = nuovo
	return s, nil
}

// modifica applica il comando ai dati e indica i file da salvare.
func (a *App) modifica(d *Dati, cmd string, arg json.RawMessage) (file []string, nuovo string, err error) {
	var in struct {
		ID, ClienteID, LavoroID, StatoID, Verso, Testo string
		Passo                                          int
		Fissato                                        bool
	}
	leggi := func(v any) bool { err = json.Unmarshal(arg, v); return err == nil }
	switch cmd {
	case "cliente.salva":
		var c Cliente
		if leggi(&c) {
			err = d.salvaCliente(c)
		}
		return []string{fClienti}, "", err
	case "lavoro.salva":
		var l Lavoro
		if leggi(&l) {
			nuovo, err = d.salvaLavoro(l, a.oggi())
		}
		return []string{fLavori}, nuovo, err
	case "stato.salva":
		var s StatoLavoro
		if leggi(&s) {
			err = d.salvaStato(s, a.oggi())
		}
		return []string{fStati, fLavori}, "", err
	case "filtro.salva":
		var f Filtro
		if leggi(&f) {
			err = d.salvaFiltro(f)
		}
		return []string{fFiltri}, "", err
	}
	if !leggi(&in) {
		return nil, "", err
	}
	switch cmd {
	case "cliente.elimina":
		return []string{fClienti}, "", d.eliminaCliente(in.ID)
	case "lavoro.elimina":
		d.Lavori = slices.DeleteFunc(d.Lavori, func(l Lavoro) bool { return l.ID == in.ID })
		return []string{fLavori}, "", nil
	case "lavoro.stato":
		return []string{fLavori}, "", d.cambiaStato(in.ID, in.StatoID, a.oggi())
	case "lavoro.fissa":
		return []string{fLavori}, "", d.fissaLavoro(in.ID, in.Fissato)
	case "nota.salva":
		return []string{fLavori}, "", d.salvaNota(in.LavoroID, in.ID, in.Testo, a.adesso())
	case "nota.elimina":
		l := d.lavoro(in.LavoroID)
		if l == nil {
			return nil, "", errLavoro
		}
		l.Note = slices.DeleteFunc(l.Note, func(n Nota) bool { return n.ID == in.ID })
		return []string{fLavori}, "", nil
	case "collegamento.salva", "collegamento.elimina":
		l, f, err := d.collegamenti(in.ClienteID, in.LavoroID)
		if err != nil {
			return nil, "", err
		}
		if cmd == "collegamento.elimina" {
			*l = slices.DeleteFunc(*l, func(c Collegamento) bool { return c.ID == in.ID })
			return []string{f}, "", nil
		}
		var c Collegamento
		if !leggi(&c) {
			return nil, "", errors.New("collegamento non valido")
		}
		return []string{f}, "", salvaCollegamento(l, c)
	case "stato.sposta":
		return []string{fStati}, "", d.spostaStato(in.ID, in.Passo)
	case "stato.elimina":
		// Prima chi usa lo stato, poi lo stato: un'interruzione non lascia riferimenti rotti.
		return []string{fLavori, fFiltri, fStati}, "", d.eliminaStato(in.ID, in.Verso, a.oggi())
	case "filtro.elimina":
		d.Filtri = slices.DeleteFunc(d.Filtri, func(f Filtro) bool { return f.ID == in.ID })
		return []string{fFiltri}, "", nil
	}
	return nil, "", errors.New("comando sconosciuto: " + cmd)
}

func (a *App) salvaPosta(arg json.RawMessage) error {
	var in struct {
		Server, Utente, Password string
		Porta                    int
	}
	if err := json.Unmarshal(arg, &in); err != nil {
		return err
	}
	c := *a.acc
	vecchia := c.Posta
	c.Posta = Posta{Server: strings.TrimSpace(in.Server), Porta: in.Porta, Utente: strings.TrimSpace(in.Utente)}
	if in.Password != "" {
		b, err := proteggi([]byte(in.Password))
		if err != nil {
			return err
		}
		c.Posta.Password = b
	} else if c.Posta.Server == vecchia.Server && c.Posta.Utente == vecchia.Utente {
		c.Posta.Password = vecchia.Password // vuota = invariata, ma solo per la stessa casella
	}
	if err := c.Posta.valida(); err != nil {
		return err
	}
	return a.salvaAccount(c)
}

// cambiaCartella usa l'archivio presente nella nuova cartella; se non c'è,
// vi copia quello attuale. La cartella precedente non viene toccata.
func (a *App) cambiaCartella() (any, error) {
	a.mu.Lock()
	attuale := a.dir()
	a.mu.Unlock()
	nuova, err := a.scegli("Scegli la cartella dei dati", attuale)
	a.mu.Lock()
	defer a.mu.Unlock()
	if errors.Is(err, zenity.ErrCanceled) {
		return a.stato(), nil
	}
	if err != nil {
		return nil, err
	}
	if !contieneArchivio(nuova) {
		d, err := carica(attuale)
		if err != nil {
			return nil, err
		}
		if err := d.salva(nuova, tuttiIFile...); err != nil {
			return nil, err
		}
	}
	if _, err := carica(nuova); err != nil {
		return nil, err
	}
	c := a.cfg
	c.Cartella = nuova
	if err := a.salvaConfig(c); err != nil {
		return nil, err
	}
	return a.stato(), nil
}

// cartellaPredefinita è "dati" accanto all'eseguibile, se esiste (programma
// portatile), altrimenti una cartella nel profilo dell'utente.
func cartellaPredefinita(exe, home string) string {
	d := filepath.Join(filepath.Dir(exe), "dati")
	if st, err := os.Stat(d); err == nil && st.IsDir() {
		return d
	}
	return filepath.Join(home, "Gestione-Lavori-Dati")
}

func fatal(err error) {
	_ = zenity.Error(err.Error(), zenity.Title(titolo))
	os.Exit(1)
}

func (a *App) pagina() string {
	return strings.NewReplacer("{{THEME}}", a.cfg.Tema, "{{LOGO}}", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(logo)).Replace(indexHTML)
}

// finestra crea la finestra e la collega ai comandi; nil se manca WebView2.
func finestra(a *App, dataPath string) webview.WebView {
	w := webview.NewWithOptions(webview.WebViewOptions{AutoFocus: true,
		DataPath:      dataPath,
		WindowOptions: webview.WindowOptions{Title: titolo, Width: 1360, Height: 880, Center: true, IconId: idIcona}})
	if w == nil {
		return nil
	}
	// I comandi girano in goroutine e rispondono con __reply, così la finestra
	// non si blocca.
	_ = w.Bind("__send", func(id int, cmd, arg string) {
		go func() {
			v, err := a.handle(cmd, json.RawMessage(arg))
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			b, e := json.Marshal([]any{id, v, msg})
			if e != nil {
				b, _ = json.Marshal([]any{id, nil, e.Error()})
			}
			w.Dispatch(func() { w.Eval("__reply(" + string(b) + ")") })
		}()
	})
	return w
}

func main() {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		fatal(err)
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		fatal(err)
	}
	a, err := nuovaApp(filepath.Join(cfgDir, "gestione-lavori"), cartellaPredefinita(exe, home))
	if err != nil {
		fatal(err)
	}
	w := finestra(a, filepath.Join(cache, "gestione-lavori", "webview"))
	if w == nil {
		fatal(errors.New("serve Microsoft Edge WebView2 Runtime"))
	}
	defer w.Destroy()
	w.SetHtml(a.pagina())
	w.Run()
}
