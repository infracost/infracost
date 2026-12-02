package terraform

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gruntwork-io/terragrunt/codegen"
	tgconfig "github.com/gruntwork-io/terragrunt/config"
	tgoptions "github.com/gruntwork-io/terragrunt/options"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateConfig_ConfinedToWorkingDir(t *testing.T) {
	tmp := t.TempDir()
	workingDir := filepath.Join(tmp, "module")
	outside := filepath.Join(tmp, "outside")
	require.NoError(t, os.MkdirAll(workingDir, 0700))
	require.NoError(t, os.MkdirAll(outside, 0700))
	require.NoError(t, os.Symlink(outside, filepath.Join(workingDir, "evil")))
	require.NoError(t, os.Symlink(filepath.Join(outside, "f.tf"), filepath.Join(workingDir, "dangling.tf")))
	require.NoError(t, os.MkdirAll(filepath.Join(workingDir, "a", "b", "c", "d"), 0700))
	require.NoError(t, os.Symlink(filepath.Join(workingDir, "a", "b", "c", "d"), filepath.Join(workingDir, "deep")))

	opts := tgoptions.NewTerragruntOptions()
	opts.DownloadDir = filepath.Join(tmp, "download")

	gen := func(path string) error {
		return generateConfig(&tgconfig.TerragruntConfig{
			GenerateConfigs: map[string]codegen.GenerateConfig{
				"x": {Path: path, Contents: "x", IfExists: codegen.ExistsOverwrite},
			},
		}, opts, workingDir)
	}

	require.NoError(t, gen("provider.tf"))
	assert.FileExists(t, filepath.Join(workingDir, "provider.tf"))

	for _, path := range []string{
		"../outside/a.tf",
		filepath.Join(outside, "b.tf"),
		"evil/c.tf",
		"deep/../../outside/d.tf",
		"dangling.tf",
		filepath.Join(workingDir, "evil") + "/../e.tf",
	} {
		assert.Error(t, gen(path), path)
	}

	entries, err := os.ReadDir(outside)
	require.NoError(t, err)
	assert.Empty(t, entries)
}
