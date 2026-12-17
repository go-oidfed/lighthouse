package config

import (
	"testing"

	"github.com/kelseyhightower/envconfig"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestLegacyCompositeWireFormatConfig(t *testing.T) {
	var yamlConf SigningConf
	require.NoError(t, yaml.Unmarshal(
		[]byte("legacy_composite_wire_format: true\n"), &yamlConf,
	))
	require.True(t, yamlConf.LegacyCompositeWireFormat)

	var zero SigningConf
	require.False(t, zero.LegacyCompositeWireFormat, "option must default to false")

	t.Setenv("LH_SIGNING_LEGACY_COMPOSITE_WIRE_FORMAT", "true")
	envConf := Config{}
	require.NoError(t, envconfig.Process("LH", &envConf))
	require.True(t, envConf.Signing.LegacyCompositeWireFormat)
}
