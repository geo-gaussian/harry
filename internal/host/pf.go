package host

import (
	"context"
	"fmt"
	"strings"

	"github.com/geo-gaussian/harry/internal/network"
)

// PFConfManager plans, validates and reloads the managed /etc/pf.conf block.
type PFConfManager interface {
	Plan(path string) (ManagedBlock, string, error)
	Validate(ctx context.Context, path string) error // pfctl -nf <candidate>
	Reload(ctx context.Context, path string) error   // pfctl -f <path>
}

// PFConf is the default PFConfManager implementation.
type PFConf struct {
	files  FileWriter
	config network.PFConfigManager
	anchor string
}

var _ PFConfManager = (*PFConf)(nil)

// NewPFConf returns a manager that plans the managed harry pf.conf
// block and delegates pfctl validation and reload through the network seam.
func NewPFConf(files FileWriter, config network.PFConfigManager) *PFConf {
	return &PFConf{files: files, config: config, anchor: network.DefaultAnchor}
}

// Plan merges the managed anchors into path and reports whether it changes.
func (p *PFConf) Plan(path string) (ManagedBlock, string, error) {
	contents, existed, err := p.files.Read(path)
	if err != nil {
		return ManagedBlock{}, "", err
	}
	updated, changed, err := UpdatePFConf(string(contents), p.anchor)
	if err != nil {
		return ManagedBlock{}, "", err
	}
	action := ActionUnchanged
	if changed {
		if existed {
			action = ActionUpdate
		} else {
			action = ActionCreate
		}
	}
	return ManagedBlock{
		Path:        path,
		MarkerStart: ManagedBegin,
		MarkerEnd:   ManagedEnd,
		Content:     []byte(updated),
		BackupPath:  path + BackupSuffix,
	}, action, nil
}

// Validate checks a candidate pf.conf with pfctl -nf.
func (p *PFConf) Validate(ctx context.Context, path string) error {
	return p.config.ValidateConfig(ctx, path)
}

// Reload loads path into the active pf ruleset.
func (p *PFConf) Reload(ctx context.Context, path string) error {
	return p.config.ReloadConfig(ctx, path)
}

// UpdatePFConf inserts or refreshes the delimited harry anchors in
// pf.conf. Unrelated lines are preserved, existing exact anchor lines outside
// the managed block are accepted when all are present, and partial or
// duplicate anchors are refused.
func UpdatePFConf(contents, anchor string) (string, bool, error) {
	if anchor == "" || strings.ContainsAny(anchor, " \t\r\n\"'#") {
		return "", false, fmt.Errorf("invalid pf anchor %q", anchor)
	}
	lines := splitManagedLines(contents)
	begin, end, err := managedBlockBounds(lines)
	if err != nil {
		return "", false, err
	}

	natLine := fmt.Sprintf("nat-anchor %q", anchor+"/*")
	rdrLine := fmt.Sprintf("rdr-anchor %q", anchor+"/*")
	anchorLine := fmt.Sprintf("anchor %q", anchor+"/*")
	natCount, rdrCount, anchorCount := 0, 0, 0
	for index, line := range lines {
		if begin != -1 && index >= begin && index <= end {
			continue
		}
		switch activePFLine(line) {
		case natLine:
			natCount++
		case rdrLine:
			rdrCount++
		case anchorLine:
			anchorCount++
		}
	}

	if begin == -1 && natCount == 1 && rdrCount == 1 && anchorCount == 1 {
		return contents, false, nil
	}
	if natCount > 0 || rdrCount > 0 || anchorCount > 0 {
		return "", false, fmt.Errorf(
			"%w: pf.conf has partial or duplicate anchors (nat-anchor=%d, rdr-anchor=%d, anchor=%d)",
			ErrManagedConflict, natCount, rdrCount, anchorCount)
	}

	block := []string{ManagedBegin, natLine, rdrLine, anchorLine, ManagedEnd}
	var merged []string
	if begin != -1 {
		merged = mergeManagedBlock(lines, block, begin, end)
	} else {
		at := firstPFFilterRule(lines)
		if at == -1 {
			merged = mergeManagedBlock(lines, block, -1, -1)
		} else {
			merged = make([]string, 0, len(lines)+len(block))
			merged = append(merged, lines[:at]...)
			merged = append(merged, block...)
			merged = append(merged, lines[at:]...)
		}
	}
	updated := joinManagedLines(merged)
	return updated, updated != contents, nil
}

// UpdateDevfsRules reuses an existing harry set or chooses the lowest
// unused number starting at 10, and returns the managed block and number.
func UpdateDevfsRules(contents string) (string, int, error) {
	lines := splitManagedLines(contents)
	begin, end, err := managedBlockBounds(lines)
	if err != nil {
		return "", 0, err
	}

	used := map[int]string{}
	harryNumbers := map[int]bool{}
	harryOutside := false
	for index, line := range lines {
		inBlock := begin != -1 && index >= begin && index <= end
		name, number, ok := parseDevfsHeader(line)
		if !ok {
			continue
		}
		if existing, exists := used[number]; exists {
			if existing != name {
				return "", 0, fmt.Errorf(
					"%w: devfs ruleset number %d is used by both %q and %q",
					ErrManagedConflict, number, existing, name)
			}
			return "", 0, fmt.Errorf(
				"%w: devfs ruleset %q is defined more than once", ErrManagedConflict, name)
		}
		used[number] = name
		if name == DevfsRulesetName {
			harryNumbers[number] = true
			if !inBlock {
				harryOutside = true
			}
		}
	}
	if len(harryNumbers) > 1 {
		return "", 0, fmt.Errorf("%w: devfs.rules defines harry more than once", ErrManagedConflict)
	}
	if begin == -1 && harryOutside {
		// An operator-managed ruleset already satisfies host-setup; leave it
		// untouched and reuse its number.
		var existing int
		for number := range harryNumbers {
			existing = number
		}
		return contents, existing, nil
	}
	if begin != -1 && harryOutside {
		return "", 0, fmt.Errorf("%w: harry is defined outside the managed block", ErrManagedConflict)
	}

	number := 0
	for candidate := range harryNumbers {
		number = candidate
	}
	if number == 0 {
		selected, err := selectDevfsNumber(used)
		if err != nil {
			return "", 0, err
		}
		number = selected
	}
	block := []string{
		ManagedBegin,
		fmt.Sprintf("[%s=%d]", DevfsRulesetName, number),
		"add include $devfsrules_hide_all",
		"add include $devfsrules_unhide_basic",
		"add include $devfsrules_unhide_login",
		ManagedEnd,
	}
	merged := mergeManagedBlock(lines, block, begin, end)
	return joinManagedLines(merged), number, nil
}

// DevfsRulesReloader reloads the kernel devfs rules through a testable seam.
type DevfsRulesReloader interface {
	Reload(ctx context.Context) error
}

// DevfsRulesManager plans and reloads the managed /etc/devfs.rules block.
type DevfsRulesManager interface {
	Plan(path string) (ManagedBlock, int, error) // reuse/select numbered set
	Reload(ctx context.Context) error
}

// DevfsRules is the default DevfsRulesManager implementation.
type DevfsRules struct {
	files    FileWriter
	reloader DevfsRulesReloader
}

var _ DevfsRulesManager = (*DevfsRules)(nil)

// NewDevfsRules returns a manager for the managed harry devfs set.
func NewDevfsRules(files FileWriter, reloader DevfsRulesReloader) *DevfsRules {
	return &DevfsRules{files: files, reloader: reloader}
}

// Plan merges the managed devfs ruleset block into path.
func (d *DevfsRules) Plan(path string) (ManagedBlock, int, error) {
	contents, _, err := d.files.Read(path)
	if err != nil {
		return ManagedBlock{}, 0, err
	}
	updated, number, err := UpdateDevfsRules(string(contents))
	if err != nil {
		return ManagedBlock{}, 0, err
	}
	return ManagedBlock{
		Path:        path,
		MarkerStart: ManagedBegin,
		MarkerEnd:   ManagedEnd,
		Content:     []byte(updated),
		BackupPath:  path + BackupSuffix,
	}, number, nil
}

// Reload asks the devfs service to load the updated rules.
func (d *DevfsRules) Reload(ctx context.Context) error {
	return d.reloader.Reload(ctx)
}

func activePFLine(line string) string {
	code := strings.TrimSpace(line)
	if index := strings.IndexByte(code, '#'); index >= 0 {
		code = strings.TrimSpace(code[:index])
	}
	return code
}

var maxDevfsRuleset = 65535

func selectDevfsNumber(used map[int]string) (int, error) {
	for number := 10; number <= maxDevfsRuleset; number++ {
		if _, exists := used[number]; !exists {
			return number, nil
		}
	}
	return 0, fmt.Errorf("%w: no unused devfs ruleset number is available", ErrManagedConflict)
}

func firstPFFilterRule(lines []string) int {
	for index, line := range lines {
		code := activePFLine(line)
		if code == "" {
			continue
		}
		fields := strings.Fields(code)
		switch strings.ToLower(fields[0]) {
		case "block", "pass", "match", "anchor", "antispoof":
			return index
		}
	}
	return -1
}
