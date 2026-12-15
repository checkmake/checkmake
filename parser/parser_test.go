package parser

import (
	"bytes"
	"log"
	"os"
	"testing"

	"github.com/checkmake/checkmake/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSimpleMakefile(t *testing.T) {
	t.Parallel()
	ret, err := Parse("../fixtures/simple.make")

	assert.Equal(t, err, nil)
	assert.Equal(t, ret.FileName, "../fixtures/simple.make")
	assert.Equal(t, len(ret.Rules), 7)
	assert.Equal(t, len(ret.Variables), 2)
	assert.Equal(t, ret.Rules[0].Target, "clean")
	assert.Equal(t, ret.Rules[0].Body, []string{"rm bar", "rm foo"})
	assert.Equal(t, ret.Rules[0].FileName, "../fixtures/simple.make")

	assert.Equal(t, ret.Rules[1].Target, "foo")
	assert.Equal(t, ret.Rules[1].Body, []string{"touch foo"})
	assert.Equal(t, ret.Rules[1].Dependencies, []string{"bar"})
	assert.Equal(t, ret.Rules[1].FileName, "../fixtures/simple.make")

	assert.Equal(t, ret.Rules[2].Target, "bar")
	assert.Equal(t, ret.Rules[2].Body, []string{"touch bar"})
	assert.Equal(t, ret.Rules[2].FileName, "../fixtures/simple.make")

	assert.Equal(t, ret.Rules[3].Target, "all")
	assert.Equal(t, ret.Rules[3].Dependencies, []string{"foo"})
	assert.Equal(t, ret.Rules[3].FileName, "../fixtures/simple.make")

	assert.Equal(t, ".PHONY", ret.Rules[5].Target)
	assert.Equal(t, []string{"all", "clean", "test"}, ret.Rules[5].Dependencies)
	assert.Equal(t, "../fixtures/simple.make", ret.Rules[5].FileName)

	assert.Equal(t, ".DEFAULT_GOAL", ret.Rules[6].Target)
	assert.Equal(t, []string{"all"}, ret.Rules[6].Dependencies)
	assert.Equal(t, "../fixtures/simple.make", ret.Rules[6].FileName)

	assert.Equal(t, ret.Variables[0].Name, "expanded")
	assert.Equal(t, ret.Variables[0].Assignment, "\"$(simple)\"")
	assert.Equal(t, ret.Variables[0].SimplyExpanded, false)
	assert.Equal(t, ret.Variables[0].SpecialVariable, false)
	assert.Equal(t, ret.Variables[0].FileName, "../fixtures/simple.make")

	assert.Equal(t, ret.Variables[1].Name, "simple")
	assert.Equal(t, ret.Variables[1].Assignment, "\"foo\"")
	assert.Equal(t, ret.Variables[1].SimplyExpanded, true)
	assert.Equal(t, ret.Variables[1].SpecialVariable, false)
	assert.Equal(t, ret.Variables[1].FileName, "../fixtures/simple.make")
}

func TestParse_IgnoresEmptyLinesInDebug(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	logger.SetLogLevel(logger.DebugLevel)
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)

	_, err := Parse("../fixtures/unknown_lines.make")
	require.NoError(t, err)

	output := buf.String()

	assert.Contains(t, output, "Unable to match line 'thisisnotarule'",
		"non-empty invalid lines should trigger a debug message")

	assert.NotContains(t, output, "Unable to match line ''",
		"empty lines should not trigger debug messages")
}

func writeTempMakefile(t *testing.T, content string) string {
	f, err := os.CreateTemp("", "*.mk")
	require.NoError(t, err)
	_, err = f.WriteString(content)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	return f.Name()
}

func TestParse_VariableVsRuleMisclassification(t *testing.T) {
	t.Parallel()
	makefile := `
ifeq ($(OS), Windows_NT)
MKDIR := $(shell which mkdir.exe)
else
MKDIR := mkdir
endif
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	varNames := make([]string, len(ret.Variables))
	for i, v := range ret.Variables {
		varNames[i] = v.Name
	}

	assert.Contains(t, varNames, "MKDIR", "MKDIR should be parsed as a variable, not a rule")
	assert.Empty(t, ret.Rules, "no rules should be parsed in this makefile")
}

func TestParse_BuildRuleRecognized(t *testing.T) {
	t.Parallel()
	makefile := `
build: clean ${BUILD_DIR}
	@echo building...
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	assert.Len(t, ret.Rules, 1)
	assert.Equal(t, "build", ret.Rules[0].Target)
	assert.Contains(t, ret.Rules[0].Dependencies, "${BUILD_DIR}")
	assert.Equal(t, "@echo building...", ret.Rules[0].Body[0])
}

func TestParse_RecipeAfterCommentsAndConditionals(t *testing.T) {
	t.Parallel()
	makefile := `output.txt: input.txt
  # Copy the input.

	cp -p $< $@

%.pdf: %.svg
ifdef RSVG_CONVERT_VERSION
	rsvg-convert -f pdf -o $@ $<
else
  ifdef INKSCAPE_VERSION
	inkscape $< --export-filename=$@
  else
	convert $< $@
  endif
endif

.PHONY: all
all:
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)
	ret, err := Parse(tmp)
	require.NoError(t, err)

	require.Len(t, ret.Rules, 4)
	assert.Equal(t, "output.txt", ret.Rules[0].Target)
	assert.Equal(t, 1, ret.Rules[0].LineNumber)
	assert.Equal(t, []string{"cp -p $< $@"}, ret.Rules[0].Body)
	assert.Equal(t, "%.pdf", ret.Rules[1].Target)
	assert.Equal(t, 6, ret.Rules[1].LineNumber)
	assert.Equal(t, []string{
		"rsvg-convert -f pdf -o $@ $<",
		"inkscape $< --export-filename=$@",
		"convert $< $@",
	}, ret.Rules[1].Body)
	assert.Equal(t, ".PHONY", ret.Rules[2].Target)
	assert.Equal(t, []string{"all"}, ret.Rules[2].Dependencies)
	assert.Empty(t, ret.Rules[3].Body)
}

func TestParse_RecipeConditionalBranchesAndBoundaries(t *testing.T) {
	t.Parallel()
	makefile := `all: ; echo inline
  ifeq ($(MODE), first)
	# shell comment
	if true; then echo shell; fi
  else ifeq ($(MODE), second)
	echo second
  else ifneq "$(MODE)" ""
	echo other
  endif # End of recipe branches.
empty:
  ifndef FLAG
  # No recipes in this branch.
  endif
.PHONY: all empty
else:
	echo target named else
ifdef := value
final:
	echo at EOF`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)
	ret, err := Parse(tmp)
	require.NoError(t, err)

	require.Len(t, ret.Rules, 5)
	assert.Equal(t, []string{
		"echo inline",
		"# shell comment",
		"if true; then echo shell; fi",
		"echo second",
		"echo other",
	}, ret.Rules[0].Body)
	assert.Equal(t, "empty", ret.Rules[1].Target)
	assert.Empty(t, ret.Rules[1].Body)
	assert.Equal(t, ".PHONY", ret.Rules[2].Target)
	assert.Equal(t, "else", ret.Rules[3].Target)
	assert.Equal(t, []string{"echo target named else"}, ret.Rules[3].Body)
	assert.Equal(t, "final", ret.Rules[4].Target)
	assert.Equal(t, 18, ret.Rules[4].LineNumber)
	assert.Equal(t, []string{"echo at EOF"}, ret.Rules[4].Body)
	require.Len(t, ret.Variables, 1)
	assert.Equal(t, "ifdef", ret.Variables[0].Name)
	assert.Equal(t, "value", ret.Variables[0].Assignment)
}

func TestParse_PatternAndPhonyRules(t *testing.T) {
	t.Parallel()
	makefile := `
%.o: %.c
	@echo compiling
.PHONY: all clean
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	targets := make([]string, len(ret.Rules))
	for i, r := range ret.Rules {
		targets[i] = r.Target
	}

	assert.Contains(t, targets, "%.o")
	assert.Contains(t, targets, ".PHONY")
}

func TestParse_TargetsWithSpecialChars(t *testing.T) {
	t.Parallel()
	makefile := `
target_with_underscores:
	echo "underscore"
target-with-hyphens  :
	echo "hyphen"
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	targets := make([]string, len(ret.Rules))
	for i, r := range ret.Rules {
		targets[i] = r.Target
	}

	assert.Contains(t, targets, "target_with_underscores")
	assert.Contains(t, targets, "target-with-hyphens")
}

func TestParse_MultipleTargetsAndSpaces(t *testing.T) {
	t.Parallel()
	makefile := `
target1 target2 : dep
	echo "build both"
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)
	require.Len(t, ret.Rules, 1)

	assert.Equal(t, "target1 target2", ret.Rules[0].Target)
	assert.Contains(t, ret.Rules[0].Dependencies, "dep")
}

func TestParse_InlineRecipeAfterColon(t *testing.T) {
	t.Parallel()
	makefile := `
inline: dep ; echo "one-line recipe"
no_deps:; echo "no deps"
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	assert.Equal(t, "inline", ret.Rules[0].Target)
	assert.Equal(t, []string{"dep"}, ret.Rules[0].Dependencies)
	assert.Contains(t, ret.Rules[0].Body[0], "echo")

	assert.Equal(t, "no_deps", ret.Rules[1].Target)
	assert.Empty(t, ret.Rules[1].Dependencies)
}

func TestParse_MultiTargetWithDepsAndInlineRecipe(t *testing.T) {
	t.Parallel()
	makefile := `
target1 target2 : dep1 dep2 ; echo "combo build"
	@echo "more lines"
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)
	require.Len(t, ret.Rules, 1)

	rule := ret.Rules[0]
	assert.Equal(t, "target1 target2", rule.Target)
	assert.Equal(t, []string{"dep1", "dep2"}, rule.Dependencies)
	assert.Contains(t, rule.Body[0], "combo build")
	assert.Contains(t, rule.Body[1], "more lines")
}

func TestParse_FileExtAndVariableTargets(t *testing.T) {
	t.Parallel()
	makefile := `
file.ext:
	touch $@
$(DIR_VAR):
	echo "dir var"
${DIR_VAR}/subdir:
	echo "subdir rule"
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	targets := make([]string, len(ret.Rules))
	for i, r := range ret.Rules {
		targets[i] = r.Target
	}

	assert.Contains(t, targets, "file.ext")
	assert.Contains(t, targets, "$(DIR_VAR)")
	assert.Contains(t, targets, "${DIR_VAR}/subdir")
}

func TestParse_RuleWithEqualsInPrereq(t *testing.T) {
	t.Parallel()
	makefile := `
target: prerequisite = value
	@echo "rule with equals"
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	require.Len(t, ret.Rules, 1)
	assert.Equal(t, "target", ret.Rules[0].Target)
	assert.Equal(t, []string{"prerequisite", "=", "value"}, ret.Rules[0].Dependencies)

	require.Len(t, ret.Rules[0].Body, 1)
	assert.Equal(t, "@echo \"rule with equals\"", ret.Rules[0].Body[0])
}

func TestParse_OtherVariableAssignments(t *testing.T) {
	t.Parallel()
	makefile := `
CONDITIONAL ?= default-value
SHELL_VAR != shell command
APPEND_VAR += more stuff
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	vars := make(map[string]Variable)
	for _, v := range ret.Variables {
		vars[v.Name] = v
	}

	condVar, ok := vars["CONDITIONAL"]
	require.True(t, ok)
	assert.Equal(t, "default-value", condVar.Assignment)
	assert.False(t, condVar.SimplyExpanded, "?= should be recursive (false)")

	shellVar, ok := vars["SHELL_VAR"]
	require.True(t, ok)
	assert.Equal(t, "shell command", shellVar.Assignment)
	assert.True(t, shellVar.SimplyExpanded, "!= should be simple (true)")

	appendVar, ok := vars["APPEND_VAR"]
	require.True(t, ok)
	assert.Equal(t, "more stuff", appendVar.Assignment)
	assert.False(t, appendVar.SimplyExpanded, "+= should default to recursive (false)")
}

func TestParse_VariableLikeRuleIsNotRule(t *testing.T) {
	t.Parallel()
	makefile := `
EXTENSION := .exe
VAR ?= foo
APPEND += bar
SHELL != echo hi
`
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	assert.Empty(t, ret.Rules, "variable assignments with ':=' or similar should not create rules")

	varNames := make([]string, len(ret.Variables))
	for i, v := range ret.Variables {
		varNames[i] = v.Name
	}

	assert.Contains(t, varNames, "EXTENSION")
	assert.Contains(t, varNames, "VAR")
	assert.Contains(t, varNames, "APPEND")
	assert.Contains(t, varNames, "SHELL")
}

func TestParse_MultilinePhonyDeclaration(t *testing.T) {
	t.Parallel()
	ret, err := Parse("../fixtures/multiline_phony.make")
	require.NoError(t, err)

	var phony *Rule
	for i := range ret.Rules {
		if ret.Rules[i].Target == ".PHONY" {
			phony = &ret.Rules[i]
			break
		}
	}
	require.NotNil(t, phony, "expected a .PHONY rule to be parsed")

	assert.Equal(t, []string{"init", "sync", "all", "clean", "test"}, phony.Dependencies,
		"backslash-continued .PHONY dependencies should all be collected, without a literal backslash token")
}

func TestParse_LineContinuationInRuleDependencies(t *testing.T) {
	t.Parallel()
	makefile := "all: dep1 dep2 \\\n     dep3\n\techo hi\n"
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	require.Len(t, ret.Rules, 1)
	assert.Equal(t, "all", ret.Rules[0].Target)
	assert.Equal(t, []string{"dep1", "dep2", "dep3"}, ret.Rules[0].Dependencies)
}

func TestParse_LineContinuationCollapsesSurroundingWhitespace(t *testing.T) {
	t.Parallel()
	makefile := "VALUE := left   \\\n  right\n"
	tmp := writeTempMakefile(t, makefile)
	defer os.Remove(tmp)

	ret, err := Parse(tmp)
	require.NoError(t, err)

	require.Len(t, ret.Variables, 1)
	assert.Equal(t, "left right", ret.Variables[0].Assignment)
}
