package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func certificate(ip netip.Addr) (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	now := time.Now()
	tpl := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: "SharingIsCaring"}, IPAddresses: []net.IP{ip.AsSlice()}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.Add(30 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, fmt.Sprintf("%X", sha256.Sum256(der)), nil
}

func server(s *share, cert tls.Certificate) *http.Server {
	return &http.Server{
		Handler: s, ReadHeaderTimeout: 8 * time.Second, ReadTimeout: 20 * time.Second,
		// Downloads refresh their own deadline as bytes move.
		WriteTimeout: 60 * time.Second, IdleTimeout: 90 * time.Second,
		MaxHeaderBytes: 16384, ErrorLog: log.New(io.Discard, "", 0),
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}},
	}
}

func sharePath(answer string) (string, error) {
	name := strings.TrimSpace(strings.Trim(answer, "\""))
	if name == "" {
		return "", errors.New("choose a nonempty folder path")
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

func ask(in *bufio.Reader, prompt string) (string, error) {
	fmt.Print(prompt)
	line, err := in.ReadString('\n')
	return strings.TrimSpace(line), err
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "firewall" {
		return firewallCommand(os.Args[2:])
	}
	local := flag.Bool("local", false, "preview on [::1] only, skipping firewall setup")
	dir := flag.String("dir", "", "suggest a folder for this run instead of the saved folder or Downloads")
	unlocked := flag.Bool("no-lock", false, "allow edits during downloads (could corrupt a transfer)")
	manual := flag.Bool("manual", false, "skip router automation and choose a direct connection")
	forget := flag.Bool("forget", false, "forget the saved mode for the selected network before choosing")
	versionFlag := flag.Bool("version", false, "print application version and exit")
	flag.Parse()
	if *versionFlag {
		fmt.Println("SharingIsCaring " + appVersion)
		return nil
	}
	if *manual && *local {
		return errors.New("choose either -local or -manual")
	}
	if flag.NArg() != 0 {
		return errors.New("usage: SharingIsCaring [-local | -manual] [-forget] [-dir path] [-no-lock] or firewall status|install|repair|remove")
	}
	if windows.GetCurrentProcessToken().IsElevated() && !*local {
		return errors.New("open without administrator rights. Only firewall setup needs elevation")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	prefs, prefErr := loadPreferences(filepath.Dir(exe), filepath.Join(os.Getenv("LOCALAPPDATA"), "SharingIsCaring"))
	in := bufio.NewReader(os.Stdin)
	fmt.Println("\n" + ui.brand())
	if prefErr != nil {
		prefs.log = ""
		fmt.Println(ui.warn("Activity will stay in memory. " + clean(prefErr.Error(), 160)))
	} else if prefs.log != "" {
		fmt.Println(ui.note("Download history is on. Press L during sharing to view it."))
	}
	root, err := chooseFolder(in, prefs, *dir, consolePicker())
	if err != nil {
		return err
	}
	defer root.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return launch(ctx, in, root, !*unlocked, *local, *manual, *forget, prefs)
}

func main() {
	restore := initTerminal()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "\n"+stderrTerminal().fail("Stopped"), clean(err.Error(), 0))
		if len(os.Args) == 1 {
			ask(bufio.NewReader(os.Stdin), "  Press Enter to close. ")
		}
		restore()
		os.Exit(1)
	}
	restore()
}
