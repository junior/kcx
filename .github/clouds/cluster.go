// Command cluster stands in for the clusters in the recordings of docs/clouds.md: an
// API server on 127.0.0.1 that knows its version, nodes and namespaces, and nothing
// else. Which cloud's it shows goes by the token that stand-in.sh hands out for that
// cloud. It writes its address and its certificate to the directory it is given.
// Every name is made up.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type object map[string]any

type cloud struct {
	version string
	nodes   []string
}

var clouds = map[string]cloud{
	"aws":         {"v1.36.4-eks-1a2b3c4", []string{"ip-10-0-1-17.ec2.internal", "ip-10-0-2-204.ec2.internal", "ip-10-0-3-96.ec2.internal"}},
	"azure":       {"v1.36.4", []string{"aks-default-31482790-vmss000000", "aks-default-31482790-vmss000001", "aks-default-31482790-vmss000002"}},
	"gcp":         {"v1.36.4-gke.1234000", []string{"gke-web-default-pool-5f0c1d2e-4b7q", "gke-web-default-pool-5f0c1d2e-8k3x", "gke-web-default-pool-5f0c1d2e-t9zd"}},
	"oci":         {"v1.36.4", []string{"10.0.10.24", "10.0.10.87", "10.0.10.153"}},
	"betterstack": {version: "v1.37.1"},
}

func main() {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(err)
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(1), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	check(err)
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	check(err)
	ca := base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	check(os.WriteFile(filepath.Join(os.Args[1], "ca"), []byte(ca), 0o600))
	check(os.WriteFile(filepath.Join(os.Args[1], "server"), []byte("https://"+l.Addr().String()), 0o600))
	check(http.Serve(l, http.HandlerFunc(answer)))
}

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func answer(w http.ResponseWriter, r *http.Request) {
	c, ok := clouds[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")]
	code, body := http.StatusOK, object{}
	switch r.URL.Path {
	case "/version":
		body = object{"major": "1", "minor": "36", "gitVersion": c.version}
	case "/api":
		body = object{"kind": "APIVersions", "versions": []string{"v1"}}
	case "/apis":
		body = object{"kind": "APIGroupList", "apiVersion": "v1", "groups": []string{}}
	case "/api/v1":
		body = object{"kind": "APIResourceList", "groupVersion": "v1", "resources": []object{
			{"name": "nodes", "singularName": "node", "kind": "Node", "verbs": []string{"get", "list"}, "shortNames": []string{"no"}},
			{"name": "namespaces", "singularName": "namespace", "kind": "Namespace", "verbs": []string{"delete", "get", "list"}, "shortNames": []string{"ns"}},
		}}
	case "/api/v1/nodes":
		var rows [][]string
		for _, n := range c.nodes {
			rows = append(rows, []string{n, "Ready", "<none>", "41d", c.version})
		}
		body = table([]string{"Name", "Status", "Roles", "Age", "Version"}, rows)
	case "/api/v1/namespaces":
		body = table([]string{"Name", "Status", "Age"}, [][]string{{"default", "Active", "41d"}, {"kube-node-lease", "Active", "41d"}, {"kube-public", "Active", "41d"}, {"kube-system", "Active", "41d"}, {"shop", "Active", "12d"}})
	default:
		code = http.StatusNotFound
	}
	if !ok {
		code = http.StatusUnauthorized
	}
	if code != http.StatusOK {
		body = object{"kind": "Status", "apiVersion": "v1", "status": "Failure", "message": http.StatusText(code), "code": code}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// table is a list as kubectl asks for it: the columns to print, and their cells.
func table(names []string, cells [][]string) object {
	var columns, rows []object
	for _, n := range names {
		columns = append(columns, object{"name": n, "type": "string"})
	}
	for _, c := range cells {
		rows = append(rows, object{"cells": c, "object": object{"kind": "PartialObjectMetadata", "apiVersion": "meta.k8s.io/v1", "metadata": object{"name": c[0]}}})
	}
	return object{"kind": "Table", "apiVersion": "meta.k8s.io/v1", "metadata": object{}, "columnDefinitions": columns, "rows": rows}
}
