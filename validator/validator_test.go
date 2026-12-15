package validator

import (
	"os"
	"testing"

	"github.com/checkmake/checkmake/config"
	"github.com/checkmake/checkmake/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidator(t *testing.T) {
	violations := Validate(parser.Makefile{}, &config.Config{})
	assert.Equal(t, 3, len(violations))
}

func TestValidatorMultipleTargetsShareRecipe(t *testing.T) {
	f, err := os.CreateTemp("", "*.mk")
	require.NoError(t, err)
	defer os.Remove(f.Name())
	_, err = f.WriteString(".PHONY: all clean test\n\nall clean test:\n\t@echo Target $@\n")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	makefile, err := parser.Parse(f.Name())
	require.NoError(t, err)

	assert.Empty(t, Validate(makefile, &config.Config{}))
}
