package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Posta è la casella da cui parte il codice di recupero.
type Posta struct {
	Server   string `json:"server"`
	Porta    int    `json:"porta"`
	Utente   string `json:"utente"`   // è anche il mittente
	Password []byte `json:"password"` // protetta con DPAPI: leggibile solo da questo utente Windows
}

func (p Posta) pronta() bool { return p.Server != "" && len(p.Password) > 0 }

func (p Posta) valida() error {
	if p.Server == "" || strings.ContainsAny(p.Server, " /:\r\n") {
		return errors.New("server di posta non valido (es. smtp.gmail.com)")
	}
	if p.Porta < 1 || p.Porta > 65535 {
		return errors.New("porta non valida")
	}
	if m, err := mail.ParseAddress(p.Utente); err != nil || m.Address != p.Utente {
		return errors.New("indirizzo della casella non valido")
	}
	if len(p.Password) == 0 {
		return errors.New("password della casella: campo obbligatorio")
	}
	return nil
}

func dpapi(b []byte, f func(in, out *windows.DataBlob) error) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("password mancante")
	}
	in, out := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}, windows.DataBlob{}
	if err := f(&in, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

func proteggi(b []byte) ([]byte, error) {
	return dpapi(b, func(in, out *windows.DataBlob) error {
		return windows.CryptProtectData(in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, out)
	})
}

func scopri(b []byte) ([]byte, error) {
	return dpapi(b, func(in, out *windows.DataBlob) error {
		return windows.CryptUnprotectData(in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, out)
	})
}

// errPasswordApp: Google rifiuta la password. Il testo guida alla soluzione.
type errPasswordApp struct{ err error }

func (e errPasswordApp) Unwrap() error { return e.err }
func (e errPasswordApp) Error() string {
	return `Google ha rifiutato la password della casella. Serve una “password per le app”: un codice di 16 lettere, diverso dalla password normale dell'account.

Come crearla
1. Apri https://myaccount.google.com/apppasswords con lo stesso account Gmail scritto in “Indirizzo della casella”.
2. Scrivi un nome, ad esempio Gestione lavori, e premi Crea.
3. Copia subito le 16 lettere: Google non le mostra più.

Nel programma
1. In Parametri incolla le 16 lettere, senza spazi, in “Password della casella”.
2. Premi Salva, poi Invia email di prova.

Se Google dice che l'opzione non è disponibile
• Attiva la verifica in due passaggi: https://myaccount.google.com/security
• Se è un account aziendale o scolastico può averla bloccata l'amministratore: usa un Gmail personale.
• Con il Programma di protezione avanzata non è permessa: usa un'altra casella.

Se la password per le app era già inserita, potrebbe essere stata annullata (succede quando si cambia la password Google): creane una nuova.

Risposta del server: ` + e.err.Error()
}

// erroreAccesso riconosce il rifiuto della password da parte di Google (534 e 535).
func erroreAccesso(server string, err error) error {
	var r *textproto.Error
	if errors.As(err, &r) && (r.Code == 534 || r.Code == 535) &&
		(strings.EqualFold(server, "smtp.gmail.com") || strings.Contains(r.Msg, "gsmtp")) {
		return errPasswordApp{err}
	}
	return fmt.Errorf("accesso alla casella rifiutato: %w", err)
}

// inviaEmail usa TLS diretto sulla porta 465 e STARTTLS sulle altre; senza
// cifratura rifiuta di inviare, tranne che verso questo stesso PC.
func inviaEmail(p Posta, a, oggetto, corpo string) error {
	pw, err := scopri(p.Password)
	if err != nil {
		return fmt.Errorf("password della casella non leggibile, reinseriscila nei Parametri: %w", err)
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(p.Server, strconv.Itoa(p.Porta)), 15*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(40 * time.Second))
	cfg := &tls.Config{ServerName: p.Server}
	if p.Porta == 465 {
		conn = tls.Client(conn, cfg)
	}
	c, err := smtp.NewClient(conn, p.Server)
	if err != nil {
		return err
	}
	defer c.Close()
	if p.Porta != 465 {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(cfg); err != nil {
				return err
			}
		} else if p.Server != "localhost" {
			return errors.New("il server non offre una connessione cifrata")
		}
	}
	if err := c.Auth(smtp.PlainAuth("", p.Utente, string(pw), p.Server)); err != nil {
		return erroreAccesso(p.Server, err)
	}
	if err := c.Mail(p.Utente); err != nil {
		return err
	}
	if err := c.Rcpt(a); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	from := mail.Address{Name: titolo, Address: p.Utente}
	_, dominio, _ := strings.Cut(p.Utente, "@")
	_, err = fmt.Fprintf(w, "From: %s\r\nTo: <%s>\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n%s",
		from.String(), a, mime.QEncoding.Encode("utf-8", oggetto), time.Now().Format(time.RFC1123Z), nuovoID(), dominio, corpo)
	if err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	_ = c.Quit() // il messaggio è già stato accettato
	return nil
}
