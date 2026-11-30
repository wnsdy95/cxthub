//go:build ignore

// fakegh is a fake GitHub for scripts/compat-v032.sh. It is an HTTPS proxy
// that answers CONNECT to github.com:443 and to
// release-assets.githubusercontent.com:443 with a local copy of the
// releases page, so that a real release build of cxt, whose release host is
// fixed in the program, can be pointed at it with HTTPS_PROXY and
// SSL_CERT_FILE. It is a test tool only; nothing ships it.
//
//	go run fakegh.go -root DIR -ca CA.pem -log REQUESTS [-addr 127.0.0.1:0]
//
// DIR/latest holds the tag that releases/latest names (none while it is
// missing or empty), and DIR/<tag>/ the assets of each release. Both are
// read for every request, so the latest release can change while it runs.
// It prints the address it listens on as its first line. It refuses a
// tunnel to any other host and logs that, so the caller can tell when cxt
// tried to reach something else.
//
// As GitHub does, releases/latest is a redirect to releases/tag/<tag>, and
// a download from releases/download/<tag>/<name> is a redirect to
// release-assets.githubusercontent.com, which serves the file as
// application/octet-stream. A missing asset is a 404 from github.com.
package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	githubHost = "github.com"
	assetsHost = "release-assets.githubusercontent.com"
	repoPath   = "/wnsdy95/cxthub/releases"
	assetsPath = "/github-production-release-asset/"
)

func main() {
	root := flag.String("root", "", "the directory holding latest and one directory per tag")
	caPath := flag.String("ca", "", "where to write the CA certificate (PEM) that the client must trust")
	addr := flag.String("addr", "127.0.0.1:0", "the address to listen on")
	logPath := flag.String("log", "", "where to log each request")
	flag.Parse()
	if *root == "" || *caPath == "" || *logPath == "" {
		log.Fatal("fakegh: -root, -ca and -log are required")
	}

	cert, err := certificates(*caPath)
	if err != nil {
		log.Fatal(err)
	}
	logFile, err := os.Create(*logPath)
	if err != nil {
		log.Fatal(err)
	}
	var logMu sync.Mutex
	logLine := func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		fmt.Fprintf(logFile, format+"\n", args...)
		_ = logFile.Sync()
	}

	site := &site{root: *root, log: logLine}
	tunnels := &chanListener{conns: make(chan net.Conn), done: make(chan struct{})}
	server := &http.Server{Handler: site, ReadHeaderTimeout: 30 * time.Second}
	go func() { _ = server.Serve(tunnels) }()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(ln.Addr().String())
	_ = os.Stdout.Sync()
	tlsConfig := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{"http/1.1"}, MinVersion: tls.VersionTLS12}
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go func(c net.Conn) {
			_ = c.SetDeadline(time.Now().Add(30 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(c))
			if err != nil {
				c.Close()
				return
			}
			if req.Method != http.MethodConnect || (req.Host != githubHost+":443" && req.Host != assetsHost+":443") {
				logLine("REFUSED %s %s", req.Method, req.Host)
				fmt.Fprint(c, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
				c.Close()
				return
			}
			_ = c.SetDeadline(time.Time{})
			fmt.Fprint(c, "HTTP/1.1 200 Connection established\r\n\r\n")
			tunnels.conns <- tls.Server(c, tlsConfig)
		}(c)
	}
}

// site is the fake github.com and release-assets.githubusercontent.com.
type site struct {
	root string
	log  func(format string, args ...any)
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	status := s.serve(w, r)
	s.log("%s %s %s %d", r.Method, r.Host, r.URL.Path, status)
}

func (s *site) serve(w http.ResponseWriter, r *http.Request) int {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return http.StatusMethodNotAllowed
	}
	switch r.Host {
	case githubHost:
		if r.URL.Path == repoPath+"/latest" {
			tag := s.latest()
			if tag == "" {
				http.NotFound(w, r)
				return http.StatusNotFound
			}
			w.Header().Set("Location", "https://"+githubHost+repoPath+"/tag/"+tag)
			w.WriteHeader(http.StatusFound)
			return http.StatusFound
		}
		if rest, ok := strings.CutPrefix(r.URL.Path, repoPath+"/download/"); ok {
			tag, name, ok := strings.Cut(rest, "/")
			if !ok || !s.exists(tag, name) {
				http.NotFound(w, r)
				return http.StatusNotFound
			}
			target := url.URL{Scheme: "https", Host: assetsHost, Path: assetsPath + tag + "/" + name,
				RawQuery: "response-content-disposition=" + url.QueryEscape("attachment; filename="+name) + "&response-content-type=application%2Foctet-stream"}
			w.Header().Set("Location", target.String())
			w.WriteHeader(http.StatusFound)
			return http.StatusFound
		}
	case assetsHost:
		if rest, ok := strings.CutPrefix(r.URL.Path, assetsPath); ok {
			tag, name, ok := strings.Cut(rest, "/")
			if ok && s.exists(tag, name) {
				body, err := os.ReadFile(filepath.Join(s.root, tag, name))
				if err == nil {
					w.Header().Set("Content-Type", "application/octet-stream")
					_, _ = w.Write(body)
					return http.StatusOK
				}
			}
		}
	}
	http.NotFound(w, r)
	return http.StatusNotFound
}

// latest is the tag in root/latest, or "" when there is none.
func (s *site) latest() string {
	b, err := os.ReadFile(filepath.Join(s.root, "latest"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// exists reports whether root/tag/name is a regular file. Both names must be
// one path element.
func (s *site) exists(tag, name string) bool {
	for _, part := range []string{tag, name} {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return false
		}
	}
	info, err := os.Lstat(filepath.Join(s.root, tag, name))
	return err == nil && info.Mode().IsRegular()
}

// certificates writes a fresh CA to caPath and returns a server certificate
// for both hosts, signed by it. The keys never leave this process.
func certificates(caPath string) (tls.Certificate, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fakegh test CA"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		return tls.Certificate{}, err
	}
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o644); err != nil {
		return tls.Certificate{}, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	leafTemplate := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: githubHost},
		DNSNames: []string{githubHost, assetsHost}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}, nil
}

// chanListener hands the tunneled connections to one http.Server.
type chanListener struct {
	conns chan net.Conn
	done  chan struct{}
	once  sync.Once
}

func (l *chanListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *chanListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return nil
}

func (l *chanListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
