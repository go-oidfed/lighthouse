package lighthouse

import (
	"bytes"
	"os"

	"github.com/jwx-go/compsig/v4"
	"github.com/rs/zerolog/log"

	"github.com/go-oidfed/lib/jwx"
	"github.com/go-oidfed/lib/jwx/keymanagement/kms"
)

// SetLegacyCompositeWireFormat enables or disables verification of composite
// (PQC-hybrid) signatures in the legacy pre-0.16 wire format, which signed
// base64url(M') instead of raw M'. It is a temporary compatibility switch and
// will be removed in a future release. Signing always uses the current format.
func SetLegacyCompositeWireFormat(enabled bool) {
	compsig.SetLegacyBase64URLVerification(enabled)
}

// migratingPEMStorer wraps a kms.PEMStorer and rewrites composite private keys
// stored in the legacy pre-0.16 encoding (ECDSA private key as a raw scalar)
// to the draft-07 encoding (DER ECPrivateKey) when they are read.
type migratingPEMStorer struct {
	inner kms.PEMStorer
}

func newMigratingPEMStorer(inner kms.PEMStorer) kms.PEMStorer {
	return &migratingPEMStorer{inner: inner}
}

func (s *migratingPEMStorer) ReadPEM(kid string) ([]byte, error) {
	data, err := s.inner.ReadPEM(kid)
	if err != nil {
		return nil, err
	}
	migrated, changed := migrateLegacyCompositeKeyPEM(data)
	if !changed {
		return data, nil
	}
	if err := s.inner.WritePEM(kid, migrated); err != nil {
		log.Warn().Err(err).Str("kid", kid).
			Msg("failed to persist migrated composite private key encoding")
	} else {
		log.Info().Str("kid", kid).
			Msg("migrated composite private key to draft-07 encoding")
	}
	return migrated, nil
}

func (s *migratingPEMStorer) WritePEM(kid string, data []byte) error {
	return s.inner.WritePEM(kid, data)
}

// migrateLegacyCompositeKeyPEM re-encodes a composite private key PEM from the
// legacy raw-scalar encoding to the draft-07 encoding. It returns changed=false
// for non-composite keys and for composite keys already in the current format.
func migrateLegacyCompositeKeyPEM(data []byte) ([]byte, bool) {
	// ParseSignerFromPEM selects the composite parser for any composite
	// algorithm and reads the actual algorithm from the PKCS#8 OID.
	sk, err := jwx.ParseSignerFromPEM(data, compsig.MLDSA44ES256())
	if err != nil {
		return data, false
	}
	exported := jwx.ExportSignerAsPEM(sk)
	if exported == nil || bytes.Equal(exported, data) {
		return data, false
	}
	return exported, true
}

// migrateLegacyCompositeKeyFile rewrites a single-key PEM file in place when
// it contains a composite private key in the legacy encoding.
func migrateLegacyCompositeKeyFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	migrated, changed := migrateLegacyCompositeKeyPEM(data)
	if !changed {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, migrated, 0o600); err != nil {
		log.Warn().Err(err).Str("file", path).
			Msg("failed to persist migrated composite private key encoding")
		return nil
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		log.Warn().Err(err).Str("file", path).
			Msg("failed to persist migrated composite private key encoding")
		return nil
	}
	log.Info().Str("file", path).Msg("migrated composite private key to draft-07 encoding")
	return nil
}
