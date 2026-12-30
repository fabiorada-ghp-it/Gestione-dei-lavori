package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	reDisco = regexp.MustCompile(`^[A-Za-z]:[\\/]`)
	reSito  = regexp.MustCompile(`^(localhost|[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+)(:\d+)?([/?#].*)?$`)
)

// normalizza accetta solo siti http(s) e percorsi assoluti: nient'altro può
// essere aperto dal programma. A un sito senza schema aggiunge https://.
func normalizza(s string) (indirizzo string, sito bool, err error) {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), `"`))
	if s == "" {
		return "", false, errors.New("Indirizzo: campo obbligatorio")
	}
	if len(s) > 2000 || strings.ContainsAny(s, "\r\n\x00\"") {
		return "", false, errors.New("indirizzo non valido")
	}
	if reDisco.MatchString(s) || strings.HasPrefix(s, `\\`) {
		p := filepath.Clean(s)
		if strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\\?\`) {
			return "", false, errors.New("percorso non valido")
		}
		return p, false, nil
	}
	if reSito.MatchString(s) {
		s = "https://" + s
	}
	u, e := url.Parse(s)
	if e != nil || u.Host == "" || !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return "", false, errors.New(`indirizzo non valido: scrivi un sito (https://…), una cartella (C:\…) o una cartella di rete (\\server\…)`)
	}
	return u.String(), true, nil
}

func shellApri(s string) error {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, nil, p, nil, nil, windows.SW_SHOWNORMAL)
}

// apri apre il sito nel browser o la cartella in Esplora file. Un file non
// viene mai eseguito: si mostra selezionato nella sua cartella.
func apri(s string) error {
	p, sito, err := normalizza(s)
	if err != nil {
		return err
	}
	if sito {
		return shellApri(p)
	}
	st, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("percorso non raggiungibile: %s", p)
	}
	if st.IsDir() {
		if !strings.HasSuffix(p, `\`) {
			p += `\` // evita che la shell scelga un file omonimo, es. "Dati.exe"
		}
		return shellApri(p)
	}
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`}
	return c.Start()
}
