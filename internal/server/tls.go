// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"os"
	"sync"
	"time"
)

// certStore 는 인증서 파일이 바뀌면 재시작 없이 다시 읽는다. 새 파일이 잘못됐으면 쓰던 것을 계속 쓴다
type certStore struct {
	certFile, keyFile string
	log               *slog.Logger
	mu                sync.Mutex
	cur               *tls.Certificate
	stamp             string
	checked           time.Time
	problem           string
}

func fileStamp(files ...string) string {
	s := ""
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			s += fmt.Sprintf("%d/%d;", st.ModTime().UnixNano(), st.Size())
		} else {
			s += "-;"
		}
	}
	return s
}

func loadCert(certFile, keyFile string) (*tls.Certificate, error) {
	c, err := tls.LoadX509KeyPair(certFile, keyFile) // 짝이 안 맞으면 여기서 오류
	if err != nil {
		return nil, err
	}
	if c.Leaf == nil {
		if c.Leaf, err = x509.ParseCertificate(c.Certificate[0]); err != nil {
			return nil, err
		}
	}
	now := time.Now()
	if now.After(c.Leaf.NotAfter) {
		return nil, fmt.Errorf("만료된 인증서입니다 (%s)", c.Leaf.NotAfter.Format("2006-01-02"))
	}
	if now.Before(c.Leaf.NotBefore) {
		return nil, fmt.Errorf("아직 유효하지 않은 인증서입니다 (%s 부터)", c.Leaf.NotBefore.Format("2006-01-02"))
	}
	if len(c.Leaf.DNSNames)+len(c.Leaf.IPAddresses) == 0 {
		return nil, errors.New("인증서에 주소(SAN)가 없어 브라우저가 받지 않습니다")
	}
	return &c, nil
}

func newCertStore(certFile, keyFile string, log *slog.Logger) (*certStore, error) {
	c, err := loadCert(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("HTTPS 인증서 오류 (%s): %w", certFile, err)
	}
	return &certStore{certFile: certFile, keyFile: keyFile, log: log, cur: c, stamp: fileStamp(certFile, keyFile), checked: time.Now()}, nil
}

func (s *certStore) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.checked) > 5*time.Second {
		s.checked = time.Now()
		if st := fileStamp(s.certFile, s.keyFile); st != s.stamp {
			s.stamp = st
			if c, err := loadCert(s.certFile, s.keyFile); err != nil {
				s.problem = err.Error()
				s.log.Error("new TLS certificate rejected, keeping the current one", "file", s.certFile, "err", err)
			} else {
				s.cur, s.problem = c, ""
				s.log.Info("TLS certificate reloaded", "not_after", c.Leaf.NotAfter)
			}
		}
	}
	return s.cur, nil
}

// notice 는 관리자 화면에 보여 줄 인증서 경고
func (s *certStore) notice() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.problem != "" {
		return "새 HTTPS 인증서를 적용하지 못해 이전 인증서를 쓰고 있습니다: " + s.problem
	}
	if d := time.Until(s.cur.Leaf.NotAfter); d < 30*24*time.Hour {
		return fmt.Sprintf("HTTPS 인증서가 %s 에 만료됩니다 (%d일 남음).", s.cur.Leaf.NotAfter.Format("2006-01-02"), int(d.Hours()/24))
	}
	return ""
}

func writePEM(path, typ string, der []byte, mode os.FileMode) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), mode)
}

// selfSigned 는 내부 CA 와 그 CA 로 발급한 웹 인증서를 만든다. CA 를 PC 에 등록하면 브라우저 경고가 없어짐
func selfSigned(caCert, caKey, cert, key string) error {
	serial := func() *big.Int { n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120)); return n }
	now := time.Now().Add(-time.Hour)
	ck, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	ca := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: "pgmonhub internal CA (" + host + ")"}, NotBefore: now, NotAfter: now.AddDate(10, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &ck.PublicKey, ck)
	if err != nil {
		return err
	}
	wk, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	// 브라우저가 받는 최대 기간(825일)보다 짧게
	web := &x509.Certificate{SerialNumber: serial(), Subject: pkix.Name{CommonName: host}, NotBefore: now, NotAfter: now.AddDate(0, 0, 800),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"localhost"}}
	if host != "" && host != "localhost" {
		web.DNSNames = append(web.DNSNames, host)
	}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLinkLocalUnicast() {
			web.IPAddresses = append(web.IPAddresses, n.IP)
		}
	}
	webDER, err := x509.CreateCertificate(rand.Reader, web, ca, &wk.PublicKey, ck)
	if err != nil {
		return err
	}
	ckDER, e1 := x509.MarshalPKCS8PrivateKey(ck)
	wkDER, e2 := x509.MarshalPKCS8PrivateKey(wk)
	return errors.Join(e1, e2, writePEM(caCert, "CERTIFICATE", caDER, 0o644), writePEM(caKey, "PRIVATE KEY", ckDER, 0o600),
		writePEM(key, "PRIVATE KEY", wkDER, 0o600), writePEM(cert, "CERTIFICATE", webDER, 0o644))
}
