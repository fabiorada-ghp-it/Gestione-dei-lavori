package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	versioneDati = 1
	formatoData  = "2006-01-02"
)

type Collegamento struct {
	ID        string `json:"id"`
	Nome      string `json:"nome"`
	Indirizzo string `json:"indirizzo"` // sito http(s), cartella locale o di rete
	Nota      string `json:"nota,omitempty"`
}

type Cliente struct {
	ID           string         `json:"id"`
	Nome         string         `json:"nome"`
	Note         string         `json:"note,omitempty"`
	Collegamenti []Collegamento `json:"collegamenti"`
}

// Nota è una voce del diario di un lavoro.
type Nota struct {
	ID         string `json:"id"`
	Quando     string `json:"quando"` // RFC 3339
	Modificata string `json:"modificata,omitempty"`
	Testo      string `json:"testo"`
}

type Lavoro struct {
	ID           string         `json:"id"`
	Titolo       string         `json:"titolo"`
	Descrizione  string         `json:"descrizione"`
	ClienteID    string         `json:"clienteId"`
	StatoID      string         `json:"statoId"`
	Inizio       string         `json:"inizio,omitempty"`
	Fine         string         `json:"fine,omitempty"`    // scadenza prevista
	Chiuso       string         `json:"chiuso,omitempty"`  // giorno in cui è entrato in uno stato conclusivo
	Fissato      bool           `json:"fissato,omitempty"` // sempre in cima agli elenchi
	Note         []Nota         `json:"note"`
	Collegamenti []Collegamento `json:"collegamenti"`
}

type StatoLavoro struct {
	ID       string `json:"id"`
	Nome     string `json:"nome"`
	Colore   string `json:"colore"`
	Concluso bool   `json:"concluso,omitempty"` // il lavoro è finito: niente ritardo, si segna la data
}

type Filtro struct {
	ID        string   `json:"id"`
	Nome      string   `json:"nome"`
	Escludi   bool     `json:"escludi"` // true: tutti gli stati tranne quelli elencati
	Stati     []string `json:"stati"`   // vuoto = tutti
	ClienteID string   `json:"clienteId,omitempty"`
	Testo     string   `json:"testo,omitempty"`
	// Colonne: testo cercato in ogni colonna dell'elenco.
	Colonne map[string]string `json:"colonne,omitempty"`
}

// Dati è tutto l'archivio; ogni campo sta in un file separato.
type Dati struct {
	Clienti []Cliente     `json:"clienti"`
	Lavori  []Lavoro      `json:"lavori"`
	Stati   []StatoLavoro `json:"stati"`
	Filtri  []Filtro      `json:"filtri"`
}

type busta struct {
	Versione int             `json:"versione"`
	Dati     json.RawMessage `json:"dati"`
}

const (
	fClienti = "clienti.json"
	fLavori  = "lavori.json"
	fStati   = "stati.json"
	fFiltri  = "filtri.json"
)

var tuttiIFile = []string{fClienti, fLavori, fStati, fFiltri}

func (d *Dati) campo(file string) any {
	switch file {
	case fClienti:
		return &d.Clienti
	case fLavori:
		return &d.Lavori
	case fStati:
		return &d.Stati
	}
	return &d.Filtri
}

func statiIniziali() []StatoLavoro {
	return []StatoLavoro{
		{ID: "da-fare", Nome: "Da fare", Colore: "#7a5aa6"},
		{ID: "in-corso", Nome: "In corso", Colore: "#1a6fa8"},
		{ID: "in-attesa", Nome: "In attesa", Colore: "#f08a2c"},
		{ID: "sospeso", Nome: "Sospeso", Colore: "#8a8f98"},
		{ID: "chiuso", Nome: "Chiuso", Colore: "#3c9a5f", Concluso: true},
	}
}

func filtriIniziali() []Filtro {
	return []Filtro{
		{ID: "attivi", Nome: "Attivi", Escludi: true, Stati: []string{"chiuso", "sospeso"}},
		{ID: "chiusi", Nome: "Chiusi", Stati: []string{"chiuso", "sospeso"}},
	}
}

// carica legge l'archivio. Un file assente equivale a vuoto (o ai valori
// iniziali); uno illeggibile è un errore, così nessun comando può riscriverlo.
func carica(dir string) (*Dati, error) {
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("cartella dati non raggiungibile: %s", dir)
	}
	d := &Dati{}
	for _, f := range tuttiIFile {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if errors.Is(err, fs.ErrNotExist) {
			switch f {
			case fStati:
				d.Stati = statiIniziali()
			case fFiltri:
				d.Filtri = filtriIniziali()
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("impossibile leggere %s: %w", f, err)
		}
		var e busta
		if err = json.Unmarshal(b, &e); err == nil {
			if e.Versione != versioneDati {
				return nil, fmt.Errorf("il file %s ha una versione non supportata (%d)", f, e.Versione)
			}
			err = json.Unmarshal(e.Dati, d.campo(f))
		}
		if err != nil {
			return nil, fmt.Errorf("il file %s è danneggiato e non verrà modificato (la copia precedente è %s.bak): %w", f, f, err)
		}
	}
	return d, nil
}

func (d *Dati) salva(dir string, files ...string) error {
	for _, f := range files {
		raw, err := json.Marshal(d.campo(f))
		if err != nil {
			return err
		}
		b, err := json.MarshalIndent(busta{versioneDati, raw}, "", "  ")
		if err != nil {
			return err
		}
		if err := scrivi(filepath.Join(dir, f), b); err != nil {
			return fmt.Errorf("salvataggio di %s non riuscito: %w", f, err)
		}
	}
	return nil
}

func contieneArchivio(dir string) bool {
	for _, f := range tuttiIFile {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return true
		}
	}
	return false
}

// scrivi sostituisce il file in modo atomico e tiene la versione precedente in .bak.
func scrivi(path string, b []byte) error {
	t, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(t.Name())
	_, err = t.Write(b)
	if err == nil {
		err = t.Sync()
	}
	if e := t.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(path); err == nil {
		if err := os.WriteFile(path+".bak", old, 0o600); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Su Windows antivirus e sincronizzazione possono tenere aperto il file per
	// un attimo: si riprova per circa un secondo prima di arrendersi.
	for n := 0; ; n++ {
		if err = os.Rename(t.Name(), path); err == nil || n == 20 {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func nuovoID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
