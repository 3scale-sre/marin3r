package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestWebhookCertificatesReadsOLMSecretKeysNotProjectedFilenames(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize))
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Unix(1, 0), NotAfter: time.Unix(1000, 0),
	}

	certificate, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}

	encodedKey, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "marin3r-controller-webhook", Namespace: "install"},
		Spec: appsv1.DeploymentSpec{Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{
			Volumes: []corev1.Volume{{Name: "apiservice-cert", VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{SecretName: "serving", Items: []corev1.KeyToPath{
					{Key: corev1.TLSCertKey, Path: "apiserver.crt"},
					{Key: corev1.TLSPrivateKeyKey, Path: "apiserver.key"},
				}},
			}}},
		}}},
	}
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "serving", Namespace: "install"},
		Data: map[string][]byte{
			corev1.TLSCertKey:       pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}),
			corev1.TLSPrivateKeyKey: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encodedKey}),
		},
	}
	client := fake.NewClientBuilder().WithScheme(scheme.Scheme).WithObjects(deployment, secret).Build()
	run := &Run{Mode: "olm-selected", InstallNamespace: "install"}

	certificates, err := run.webhookCertificates(context.Background(), client)
	if err != nil {
		t.Fatalf("valid projected OLM serving certificate was rejected: %v", err)
	}

	if len(certificates) != 1 || certificates[0].SerialNumber.Cmp(template.SerialNumber) != 0 {
		t.Fatalf("did not load the mounted serving certificate: %v", certificates)
	}
}
