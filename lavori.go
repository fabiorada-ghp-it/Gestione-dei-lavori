package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var reColore = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func testo(s, campo string, max int, obbligatorio bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" && obbligatorio {
		return "", fmt.Errorf("%s: campo obbligatorio", campo)
	}
	if len([]rune(s)) > max {
		return "", fmt.Errorf("%s: massimo %d caratteri", campo, max)
	}
	return s, nil
}

func trova[T any](l []T, ok func(*T) bool) *T {
	for i := range l {
		if ok(&l[i]) {
			return &l[i]
		}
	}
	return nil
}

func (d *Dati) cliente(id string) *Cliente {
	return trova(d.Clienti, func(c *Cliente) bool { return c.ID == id })
}
func (d *Dati) lavoro(id string) *Lavoro {
	return trova(d.Lavori, func(l *Lavoro) bool { return l.ID == id })
}
func (d *Dati) stato(id string) *StatoLavoro {
	return trova(d.Stati, func(s *StatoLavoro) bool { return s.ID == id })
}

// colonneLavori sono le colonne dell'elenco, nell'ordine iniziale.
var colonneLavori = []string{"titolo", "descrizione", "cliente", "stato", "inizio", "fine", "note"}

var (
	errColonna = errors.New("colonna non valida")
	errCliente = errors.New("cliente non trovato")
	errLavoro  = errors.New("lavoro non trovato")
	errStato   = errors.New("stato non trovato")
)

func (d *Dati) salvaCliente(c Cliente) error {
	var err error
	if c.Nome, err = testo(c.Nome, "Nome", 120, true); err != nil {
		return err
	}
	if c.Note, err = testo(c.Note, "Note", 20000, false); err != nil {
		return err
	}
	if trova(d.Clienti, func(x *Cliente) bool { return x.ID != c.ID && strings.EqualFold(x.Nome, c.Nome) }) != nil {
		return fmt.Errorf("esiste già un cliente “%s”", c.Nome)
	}
	if c.ID == "" {
		d.Clienti = append(d.Clienti, Cliente{ID: nuovoID(), Nome: c.Nome, Note: c.Note})
		return nil
	}
	v := d.cliente(c.ID)
	if v == nil {
		return errCliente
	}
	v.Nome, v.Note = c.Nome, c.Note
	return nil
}

func (d *Dati) eliminaCliente(id string) error {
	if d.cliente(id) == nil {
		return errCliente
	}
	n := 0
	for _, l := range d.Lavori {
		if l.ClienteID == id {
			n++
		}
	}
	if n > 0 {
		return fmt.Errorf("il cliente ha %d lavori: eliminali o assegnali a un altro cliente", n)
	}
	if f := trova(d.Filtri, func(f *Filtro) bool { return f.ClienteID == id }); f != nil {
		return fmt.Errorf("il cliente è usato dal filtro “%s”: elimina prima il filtro", f.Nome)
	}
	d.Clienti = slices.DeleteFunc(d.Clienti, func(c Cliente) bool { return c.ID == id })
	return nil
}

// allinea segna o toglie la data di chiusura secondo lo stato del lavoro.
func (d *Dati) allinea(l *Lavoro, oggi string) {
	if s := d.stato(l.StatoID); s == nil || !s.Concluso {
		l.Chiuso = ""
	} else if l.Chiuso == "" {
		l.Chiuso = oggi
	}
}

func (d *Dati) salvaLavoro(l Lavoro, oggi string) (string, error) {
	var err error
	if l.Titolo, err = testo(l.Titolo, "Titolo", 200, true); err != nil {
		return "", err
	}
	if l.Descrizione, err = testo(l.Descrizione, "Descrizione", 20000, true); err != nil {
		return "", err
	}
	if d.cliente(l.ClienteID) == nil {
		return "", errCliente
	}
	if d.stato(l.StatoID) == nil {
		return "", errStato
	}
	for _, s := range []string{l.Inizio, l.Fine} {
		if s != "" {
			if _, err := time.Parse(formatoData, s); err != nil {
				return "", errors.New("data non valida")
			}
		}
	}
	if l.Inizio != "" && l.Fine != "" && l.Fine < l.Inizio {
		return "", errors.New("la data di fine precede la data di inizio")
	}
	if l.ID == "" {
		l.ID = nuovoID()
		d.Lavori = append(d.Lavori, Lavoro{ID: l.ID})
	}
	p := d.lavoro(l.ID)
	if p == nil {
		return "", errLavoro
	}
	p.Titolo, p.Descrizione, p.ClienteID, p.StatoID, p.Inizio, p.Fine = l.Titolo, l.Descrizione, l.ClienteID, l.StatoID, l.Inizio, l.Fine
	d.allinea(p, oggi)
	return p.ID, nil
}

func (d *Dati) cambiaStato(id, stato, oggi string) error {
	l := d.lavoro(id)
	if l == nil {
		return errLavoro
	}
	if d.stato(stato) == nil {
		return errStato
	}
	l.StatoID = stato
	d.allinea(l, oggi)
	return nil
}

func (d *Dati) fissaLavoro(id string, fissato bool) error {
	l := d.lavoro(id)
	if l == nil {
		return errLavoro
	}
	l.Fissato = fissato
	return nil
}

func (d *Dati) salvaNota(lavoroID, id, t string, adesso time.Time) error {
	l := d.lavoro(lavoroID)
	if l == nil {
		return errLavoro
	}
	t, err := testo(t, "Nota", 20000, true)
	if err != nil {
		return err
	}
	ora := adesso.Format(time.RFC3339)
	if id == "" {
		l.Note = append(l.Note, Nota{ID: nuovoID(), Quando: ora, Testo: t})
		return nil
	}
	n := trova(l.Note, func(n *Nota) bool { return n.ID == id })
	if n == nil {
		return errors.New("nota non trovata")
	}
	if n.Testo != t {
		n.Testo, n.Modificata = t, ora
	}
	return nil
}

// collegamenti restituisce l'elenco del cliente o del lavoro indicato e il file che lo contiene.
func (d *Dati) collegamenti(clienteID, lavoroID string) (*[]Collegamento, string, error) {
	if lavoroID != "" {
		if l := d.lavoro(lavoroID); l != nil {
			return &l.Collegamenti, fLavori, nil
		}
		return nil, "", errLavoro
	}
	if c := d.cliente(clienteID); c != nil {
		return &c.Collegamenti, fClienti, nil
	}
	return nil, "", errCliente
}

func salvaCollegamento(l *[]Collegamento, c Collegamento) error {
	var err error
	if c.Nome, err = testo(c.Nome, "Nome", 120, true); err != nil {
		return err
	}
	if c.Nota, err = testo(c.Nota, "Nota", 5000, false); err != nil {
		return err
	}
	if c.Indirizzo, _, err = normalizza(c.Indirizzo); err != nil {
		return err
	}
	if c.ID == "" {
		c.ID = nuovoID()
		*l = append(*l, c)
		return nil
	}
	v := trova(*l, func(x *Collegamento) bool { return x.ID == c.ID })
	if v == nil {
		return errors.New("collegamento non trovato")
	}
	*v = c
	return nil
}

func (d *Dati) salvaStato(s StatoLavoro, oggi string) error {
	var err error
	if s.Nome, err = testo(s.Nome, "Nome", 40, true); err != nil {
		return err
	}
	if !reColore.MatchString(s.Colore) {
		return errors.New("colore non valido")
	}
	if trova(d.Stati, func(x *StatoLavoro) bool { return x.ID != s.ID && strings.EqualFold(x.Nome, s.Nome) }) != nil {
		return fmt.Errorf("esiste già uno stato “%s”", s.Nome)
	}
	if s.ID == "" {
		s.ID = nuovoID()
		d.Stati = append(d.Stati, s)
		return nil
	}
	v := d.stato(s.ID)
	if v == nil {
		return errStato
	}
	*v = s
	for i := range d.Lavori {
		if d.Lavori[i].StatoID == s.ID {
			d.allinea(&d.Lavori[i], oggi)
		}
	}
	return nil
}

func (d *Dati) spostaStato(id string, passo int) error {
	i := slices.IndexFunc(d.Stati, func(s StatoLavoro) bool { return s.ID == id })
	if i < 0 {
		return errStato
	}
	if passo != 1 && passo != -1 {
		return errors.New("spostamento non valido")
	}
	if j := i + passo; j >= 0 && j < len(d.Stati) {
		d.Stati[i], d.Stati[j] = d.Stati[j], d.Stati[i]
	}
	return nil
}

// eliminaStato sposta in verso i lavori che usano lo stato.
func (d *Dati) eliminaStato(id, verso, oggi string) error {
	if d.stato(id) == nil {
		return errStato
	}
	if len(d.Stati) == 1 {
		return errors.New("deve restare almeno uno stato")
	}
	// Senza stati un filtro mostrerebbe tutto: meglio non cambiarne il senso.
	for _, f := range d.Filtri {
		if !f.Escludi && len(f.Stati) == 1 && f.Stati[0] == id {
			return fmt.Errorf("il filtro “%s” mostra solo questo stato: elimina prima il filtro", f.Nome)
		}
	}
	for i := range d.Lavori {
		if l := &d.Lavori[i]; l.StatoID == id {
			if verso == id || d.stato(verso) == nil {
				return errors.New("lo stato è in uso: scegli dove spostare i lavori")
			}
			l.StatoID = verso
			d.allinea(l, oggi)
		}
	}
	for i := range d.Filtri {
		d.Filtri[i].Stati = slices.DeleteFunc(d.Filtri[i].Stati, func(s string) bool { return s == id })
	}
	d.Stati = slices.DeleteFunc(d.Stati, func(s StatoLavoro) bool { return s.ID == id })
	return nil
}

// salvaFiltro sostituisce il filtro con lo stesso nome, se esiste.
func (d *Dati) salvaFiltro(f Filtro) error {
	var err error
	if f.Nome, err = testo(f.Nome, "Nome", 40, true); err != nil {
		return err
	}
	if f.Testo, err = testo(f.Testo, "Testo", 200, false); err != nil {
		return err
	}
	if f.ClienteID != "" && d.cliente(f.ClienteID) == nil {
		return errCliente
	}
	for k, v := range f.Colonne {
		if !slices.Contains(colonneLavori, k) {
			return errColonna
		}
		if v, err = testo(v, "Filtro di colonna", 200, false); err != nil {
			return err
		}
		if f.Colonne[k] = v; v == "" {
			delete(f.Colonne, k)
		}
	}
	for _, s := range f.Stati {
		if d.stato(s) == nil {
			return errStato
		}
	}
	if v := trova(d.Filtri, func(x *Filtro) bool { return strings.EqualFold(x.Nome, f.Nome) }); v != nil {
		f.ID = v.ID
		*v = f
		return nil
	}
	f.ID = nuovoID()
	d.Filtri = append(d.Filtri, f)
	return nil
}
