package app

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ansidev/skill-manager-cli/internal/config"
	"github.com/ansidev/skill-manager-cli/internal/source"
	"github.com/ansidev/skill-manager-cli/internal/store"
	"github.com/ansidev/skill-manager-cli/internal/targetdirs"
	"github.com/urfave/cli/v2"
	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"
)

const defaultConfigPath = "config.yaml"

// New creates a new CLI application with the given version and commit info.
func New(versionStr, commitStr string) *cli.App {
	return &cli.App{
		Name:    "skill-manager-cli",
		Usage:   "Manage agent skills for coding assistants",
		Version: fmt.Sprintf("%s (commit %s)", versionStr, commitStr),
		Commands: []*cli.Command{
			{Name: "init", Action: func(c *cli.Context) error {
				if err := config.WriteExample(defaultConfigPath); err != nil {
					return err
				}
				_, _ = fmt.Fprintln(commandWriter(c), "created config.yaml")
				return nil
			}},
			applyCommand(),
			{
				Name:   "install",
				Usage:  "Install selected skills from one repository",
				Flags:  directCommandFlags(true),
				Action: install,
			},
			{
				Name:   "uninstall",
				Usage:  "Remove selected managed skills",
				Flags:  directCommandFlags(false),
				Action: uninstall,
			},
		},

		Action: cli.ShowAppHelp,
	}
}

const (
	actionInstalled   = "installed"
	actionUninstalled = "uninstalled"
	actionSkipped     = "skipped"
	actionFailed      = "failed"
)

type operationOutcome struct {
	Operation    string
	Skill        string
	Action       string
	State        string
	Repository   string
	Source       string
	Path         string
	Targets      []string
	Mode         string
	ModeSource   string
	DryRun       bool
	Err          error
	CreatedLinks []string
	DeletedLinks []string
	StaleLinks   []staleLink
}

// staleLink is a managed symlink left in a directory the effective plan does
// not target, together with the stored copy it points at.
type staleLink struct {
	Link        string
	Destination string
}

type applyRepository struct {
	repository       config.Repository
	provider         config.Provider
	sourceLocation   string
	namedUninstalls  []config.SkillEntry
	entriesToResolve []config.SkillEntry
	workspace        *source.Workspace
	obtainErr        error
	progressBar      *mpb.Bar
}

type taskProgress struct {
	bars     *mpb.Progress
	waitOnce sync.Once
}

func newTaskProgress(writer io.Writer) *taskProgress {
	return &taskProgress{bars: mpb.New(mpb.WithOutput(writer), mpb.WithAutoRefresh())}
}

func (p *taskProgress) add(label string, after *mpb.Bar) *mpb.Bar {
	return p.addTask(label, after, false)
}

func (p *taskProgress) addSpinner(label string, after *mpb.Bar) *mpb.Bar {
	return p.addTask(label, after, true)
}

func (p *taskProgress) addTask(label string, after *mpb.Bar, spinner bool) *mpb.Bar {
	if p == nil || p.bars == nil {
		return nil
	}
	options := []mpb.BarOption{
		mpb.PrependDecorators(decor.Name(label)),
		mpb.AppendDecorators(decor.OnComplete(decor.Percentage(), "done")),
		mpb.BarRemoveOnComplete(),
	}
	if after != nil {
		options = append(options, mpb.BarQueueAfter(after), mpb.BarFillerClearOnComplete())
	}
	if spinner {
		return p.bars.AddSpinner(1, options...)
	}
	return p.bars.AddBar(1, options...)
}

func (p *taskProgress) wait() {
	if p != nil && p.bars != nil {
		p.waitOnce.Do(p.bars.Wait)
	}
}

func completeTask(bar *mpb.Bar) {
	if bar != nil {
		bar.Increment()
	}
}

func abortTasks(bars []*mpb.Bar) {
	for _, bar := range bars {
		if bar != nil {
			bar.Abort(true)
		}
	}
}

func symlinkTaskBars(progress *taskProgress, targets []string, skillName string, after *mpb.Bar) []*mpb.Bar {
	bars := make([]*mpb.Bar, 0, len(targets))
	for _, target := range targets {
		after = progress.add("Create symlink: "+filepath.Join(target, skillName), after)
		bars = append(bars, after)
	}
	return bars
}

func lastTaskBar(bars []*mpb.Bar, fallback *mpb.Bar) *mpb.Bar {
	if len(bars) == 0 {
		return fallback
	}
	return bars[len(bars)-1]
}

func applyCommand() *cli.Command {
	return &cli.Command{
		Name:  "apply",
		Usage: "apply the configured skill state",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "skip confirmation"},
			&cli.BoolFlag{Name: "dry-run", Usage: "show planned operations without changing files"},
			&cli.BoolFlag{Name: "debug", Aliases: []string{"d"}, Usage: "show operation diagnostics"},
			&cli.BoolFlag{Name: "overwrite", Usage: "overwrite existing skills and symlinks"},
			&cli.StringFlag{Name: "skill-dirs", Usage: "comma-separated skill directories"},
			&cli.StringFlag{Name: "agents", Aliases: []string{"a"}, Usage: "comma-separated configured agent names"},
			&cli.StringFlag{Name: "config", Aliases: []string{"c"}, Usage: "Path to the config file (default: config.yaml in the current directory)"},
			&cli.StringFlag{Name: "install-mode", Usage: "install target mode: universal-only or agent-specific"},
			&cli.BoolFlag{Name: "prune", Usage: "remove managed symlinks left in directories the effective mode excludes"},
		},
		Action: apply,
	}
}

func apply(c *cli.Context) error {
	logger := commandLogger(c, c.Bool("debug"))
	logger.Info("starting apply")
	configPath, err := applyConfigPath(c)
	if err != nil {
		return err
	}
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("load config %s: %w", configPath, err)
	}
	// Fail fast on configuration-detectable state conflicts: without a
	// wildcard entry the effective names and states are known from the
	// configuration alone, so report and exit before printing the plan,
	// requesting confirmation, or obtaining any repository.
	if conflicts := configStateConflicts(cfg); len(conflicts) > 0 {
		printSkillConflicts(commandWriter(c), conflicts)
		return fmt.Errorf("apply failed due to %d conflicting skill(s)", len(conflicts))
	}
	mode, modeSource, err := resolveRunTargets(c.String("skill-dirs"), c.String("agents"), c.String("install-mode"), cfg)
	if err != nil {
		return err
	}
	if c.Bool("dry-run") {
		printModeLine(commandWriter(c), mode, modeSource)
	}
	printApplyPlan(c.App.Writer, cfg)
	if !c.Bool("yes") && !confirmApply(c.App.Reader, c.App.Writer) {
		_, _ = fmt.Fprintln(c.App.Writer, "apply cancelled")
		return nil
	}

	storeRoot, err := storeRoot()
	if err != nil {
		return err
	}
	outcomes := make([]operationOutcome, 0)
	progress := newTaskProgress(commandWriter(c))
	defer progress.wait()
	resolver := source.NewResolver()
	repositories := make([]applyRepository, len(cfg.Skills))
	for i, repository := range cfg.Skills {
		provider := repository.EffectiveProvider()
		prepared := applyRepository{
			repository:     repository,
			provider:       provider,
			sourceLocation: repositorySource(repository.Repo, provider),
		}
		for _, entry := range repository.Skills {
			// A named uninstall does not need a repository workspace.
			if entry.State == "uninstalled" && entry.Name != "*" {
				prepared.namedUninstalls = append(prepared.namedUninstalls, entry)
			} else {
				prepared.entriesToResolve = append(prepared.entriesToResolve, entry)
			}
		}
		repositories[i] = prepared
	}

	// Phase 1: acquire every repository and resolve its configured entries
	// before performing any action, so conflicts between repositories can be
	// reported before anything is installed or removed.
	var pending []pendingSkill
	var pendingMu sync.Mutex
	var outcomeMu sync.Mutex
	appendOutcome := func(outcome operationOutcome) {
		outcomeMu.Lock()
		defer outcomeMu.Unlock()
		outcomes = append(outcomes, outcome)
	}
	addPending := func(item pendingSkill) {
		pendingMu.Lock()
		defer pendingMu.Unlock()
		pending = append(pending, item)
	}

	// Named uninstalls need no repository workspace and are ordered first so
	// reports read configuration-first.
	for i := range repositories {
		for _, entry := range repositories[i].namedUninstalls {
			pending = append(pending, pendingSkill{
				repository:     repositories[i].repository.Repo,
				sourceLocation: repositories[i].sourceLocation,
				inRepoPath:     config.JoinBase(entry.BasePath, entry.Name),
				skill:          source.ResolvedSkill{Entry: entry},
			})
		}
	}

	resolvePrepared := func(prepared *applyRepository, workspace *source.Workspace, obtainErr error) {
		prepared.workspace = workspace
		prepared.obtainErr = obtainErr
		repository := prepared.repository
		if len(prepared.entriesToResolve) == 0 {
			if workspace != nil {
				_ = workspace.Cleanup()
			}
			return
		}
		if obtainErr != nil {
			for _, entry := range prepared.entriesToResolve {
				appendOutcome(operationOutcome{
					Operation:  "apply",
					Skill:      entry.Name,
					State:      normalizeSkillState(entry.State),
					Action:     actionFailed,
					Repository: repository.Repo,
					Source:     prepared.sourceLocation,
					Path:       config.JoinBase(entry.BasePath, entry.Name),
					Targets:    nil,
					Mode:       string(mode),
					ModeSource: modeSource,
					DryRun:     c.Bool("dry-run"),
					Err:        obtainErr,
				})
			}
			return
		}
		resolution := source.ResolveSkills(prepared.workspace.Path, prepared.entriesToResolve)
		for _, failure := range resolution.Failures {
			appendOutcome(operationOutcome{
				Operation:  "apply",
				Skill:      failure.Entry.Name,
				State:      normalizeSkillState(failure.Entry.State),
				Action:     actionFailed,
				Repository: repository.Repo,
				Source:     prepared.sourceLocation,
				Path:       config.JoinBase(failure.Entry.BasePath, failure.Entry.Name),
				Targets:    nil,
				Mode:       string(mode),
				ModeSource: modeSource,
				DryRun:     c.Bool("dry-run"),
				Err:        failure.Err,
			})
		}
		for _, skill := range resolution.Skills {
			addPending(pendingSkill{
				repository:     repository.Repo,
				sourceLocation: prepared.sourceLocation,
				inRepoPath:     relativeRepositoryPath(prepared.workspace.Path, skill.Path),
				skill:          skill,
			})
		}
	}

	// Local repositories are handled in-line; remote repositories are cloned
	// with bounded parallelism. No skill operation happens until every
	// repository has been resolved.
	for i := range repositories {
		if len(repositories[i].entriesToResolve) == 0 {
			continue
		}
		if repositories[i].provider.Type == "local" {
			workspace, err := resolver.Obtain(repositories[i].repository.Repo, repositories[i].provider)
			resolvePrepared(&repositories[i], workspace, err)
		}
	}

	remote := make([]int, 0)
	for i := range repositories {
		if len(repositories[i].entriesToResolve) == 0 {
			continue
		}
		if repositories[i].provider.Type != "local" {
			remote = append(remote, i)
		}
	}
	if len(remote) > 0 {
		const maxConcurrentClones = 4
		workerCount := min(len(remote), maxConcurrentClones)
		jobs := make(chan int, len(remote))
		for _, index := range remote {
			jobs <- index
		}
		close(jobs)

		var wg sync.WaitGroup
		sem := make(chan struct{}, workerCount)
		wg.Add(workerCount)
		for range workerCount {
			go func() {
				defer wg.Done()
				for index := range jobs {
					repo := repositories[index]
					bar := progress.addSpinner("Clone repo: "+repo.repository.Repo, nil)
					repositories[index].progressBar = bar
					sem <- struct{}{}
					workspace, err := resolver.Obtain(repo.repository.Repo, repo.provider)
					<-sem
					completeTask(bar)
					resolvePrepared(&repositories[index], workspace, err)
				}
			}()
		}
		wg.Wait()
	}

	// Phase 2: detect conflicts between repositories and report them before
	// performing any action. Conflicting skills are never applied.
	conflicts := detectSkillConflicts(pending)
	if len(conflicts) > 0 {
		printSkillConflicts(commandWriter(c), conflicts)
	}
	conflictByName := make(map[string]string, len(conflicts))
	for _, conflict := range conflicts {
		conflictByName[conflict.Name] = conflict.Reason
	}

	// Phase 3: perform the operations that are free of conflicts.
	for _, item := range pending {
		plan, planErr := planForSkill(c.String("skill-dirs"), c.String("agents"), item.skill.Entry, cfg, c.String("install-mode"))
		if reason, conflicted := conflictByName[item.skill.Entry.Name]; conflicted || planErr != nil {
			err := planErr
			if conflicted {
				err = errors.New(reason)
			}
			appendOutcome(operationOutcome{
				Operation:  "apply",
				Skill:      item.skill.Entry.Name,
				State:      normalizeSkillState(item.skill.Entry.State),
				Action:     actionFailed,
				Repository: item.repository,
				Source:     item.sourceLocation,
				Path:       item.inRepoPath,
				Targets:    plan.Dirs,
				Mode:       string(mode),
				ModeSource: modeSource,
				DryRun:     c.Bool("dry-run"),
				Err:        err,
			})
			continue
		}
		outcome, _ := applySkill(logger, c, cfg, storeRoot, plan, item.repository, item.sourceLocation, item.inRepoPath, item.skill, progress, nil)
		appendOutcome(outcome)
	}

	for i := range repositories {
		if repositories[i].workspace == nil {
			continue
		}
		if err := repositories[i].workspace.Cleanup(); err != nil {
			appendOutcome(operationOutcome{
				Operation:  "apply",
				Action:     actionFailed,
				Repository: repositories[i].repository.Repo,
				Source:     repositories[i].sourceLocation,
				Mode:       string(mode),
				ModeSource: modeSource,
				DryRun:     c.Bool("dry-run"),
				Err:        fmt.Errorf("clean workspace: %w", err),
			})
		}
	}

	progress.wait()
	failed := logSummary(commandWriter(c), "apply", outcomes)
	logger.Info("finished apply", "operations", len(outcomes), "failed", failed)
	if failed > 0 {
		return fmt.Errorf("apply completed with %d failed operation(s)", failed)
	}
	return nil
}

func obtainRepositories(resolver *source.Resolver, repositories []applyRepository, progress *taskProgress) {
	remote := make([]int, 0)
	for i := range repositories {
		if len(repositories[i].entriesToResolve) == 0 {
			continue
		}
		if repositories[i].provider.Type == "local" {
			repositories[i].workspace, repositories[i].obtainErr = resolver.Obtain(repositories[i].repository.Repo, repositories[i].provider)
		} else {
			remote = append(remote, i)
		}
	}
	if len(remote) == 0 {
		return
	}

	const maxConcurrentClones = 4
	workerCount := min(len(remote), maxConcurrentClones)
	jobs := make(chan int, len(remote))
	results := make(chan struct {
		index     int
		workspace *source.Workspace
		err       error
	}, len(remote))
	for _, index := range remote {
		repositories[index].progressBar = progress.addSpinner("Clone repo: "+repositories[index].repository.Repo, nil)
		jobs <- index
	}
	close(jobs)

	var workers sync.WaitGroup
	workers.Add(workerCount)
	for range workerCount {
		go func() {
			defer workers.Done()
			for index := range jobs {
				repository := repositories[index]
				workspace, err := resolver.Obtain(repository.repository.Repo, repository.provider)
				completeTask(repository.progressBar)
				results <- struct {
					index     int
					workspace *source.Workspace
					err       error
				}{index: index, workspace: workspace, err: err}
			}
		}()
	}
	for range len(remote) {
		result := <-results
		repositories[result.index].workspace = result.workspace
		repositories[result.index].obtainErr = result.err
	}
	workers.Wait()
}

func applySkill(logger *slog.Logger, c *cli.Context, cfg *config.Config, storeRoot string, plan targetdirs.Plan, repository, sourceLocation, inRepoPath string, skill source.ResolvedSkill, progress *taskProgress, after *mpb.Bar) (operationOutcome, *mpb.Bar) {
	targets := plan.Dirs
	outcome := operationOutcome{
		Operation:  "apply",
		Skill:      skill.Entry.Name,
		State:      normalizeSkillState(skill.Entry.State),
		Repository: repository,
		Source:     sourceLocation,
		Path:       inRepoPath,
		Targets:    targets,
		Mode:       string(plan.Mode),
		ModeSource: plan.ModeSource,
		DryRun:     c.Bool("dry-run"),
	}
	if !validSkillName(skill.Entry.Name) {
		outcome.Action = actionFailed
		outcome.Err = fmt.Errorf("invalid skill name %q", skill.Entry.Name)
		return outcome, after
	}
	storePath := filepath.Join(storeRoot, skill.Entry.Name)
	for _, target := range targets {
		targetPath := filepath.Join(target, skill.Entry.Name)
		if err := validateScopedPath(storeRoot, storePath, target, targetPath); err != nil {
			outcome.Action = actionFailed
			outcome.Err = err
			return outcome, after
		}
	}
	if err := validateStoreTargetPaths(storeRoot, skill.Entry.Name, targets); err != nil {
		outcome.Action = actionFailed
		outcome.Err = err
		return outcome, after
	}
	logger.Debug("evaluating configured skill", "skill", skill.Entry.Name, "repository", repository, "path", inRepoPath)
	if outcome.DryRun {
		outcome.Action = actionForState(skill.Entry.State)
		logger.Info("dry-run: planned skill operation", "skill", skill.Entry.Name, "action", outcome.Action, "targets", strings.Join(targets, ","))
		stale, _, err := reconcileExcludedLinks(storeRoot, skill.Entry.Name, cfg, plan, false)
		if err != nil {
			outcome.Action = actionFailed
			outcome.Err = err
			return outcome, after
		}
		outcome.StaleLinks = stale
		return outcome, after
	}
	if skill.Entry.State == "uninstalled" {
		uninstallBar := progress.add("Uninstall skill: "+skill.Entry.Name, after)
		outcome.Action, outcome.Err = removeSkill(logger, storeRoot, storePath, skill.Entry.Name, cfg, plan, &outcome, c.Bool("prune"))
		completeTask(uninstallBar)
		return outcome, uninstallBar
	}
	installBar := progress.add("Install skill: "+skill.Entry.Name, after)
	symlinkBars := symlinkTaskBars(progress, targets, skill.Entry.Name, installBar)
	lastBar := lastTaskBar(symlinkBars, installBar)
	storeChanged, err := store.StoreSkill(skill.Path, storePath, c.Bool("overwrite"))
	completeTask(installBar)
	if err != nil {
		abortTasks(symlinkBars)
		outcome.Action = actionFailed
		outcome.Err = err
		return outcome, lastBar
	}
	if err := validateStoreTargetPaths(storeRoot, skill.Entry.Name, targets); err != nil {
		abortTasks(symlinkBars)
		outcome.Action = actionFailed
		outcome.Err = err
		return outcome, lastBar
	}
	linkChanged, err := linkTargets(logger, storeRoot, storePath, skill.Entry.Name, targets, symlinkBars, &outcome, c.Bool("overwrite"))
	if err != nil {
		outcome.Action = actionFailed
		outcome.Err = err
		return outcome, lastBar
	}
	stale, pruned, err := reconcileExcludedLinks(storeRoot, skill.Entry.Name, cfg, plan, c.Bool("prune"))
	if err != nil {
		outcome.Action = actionFailed
		outcome.Err = err
		return outcome, lastBar
	}
	outcome.StaleLinks = stale
	outcome.DeletedLinks = append(outcome.DeletedLinks, pruned...)
	if storeChanged || linkChanged {
		outcome.Action = actionInstalled
	} else {
		outcome.Action = actionSkipped
	}
	return outcome, lastBar
}

func validSkillName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." || name == "*" {
		return false
	}
	return name == filepath.Clean(name) && !strings.ContainsAny(name, "/\\")
}

func validateStoreTargetPaths(storeRoot, skillName string, targets []string) error {
	canonicalTargets := make([]string, 0, len(targets))
	for _, target := range targets {
		targetPath := filepath.Join(target, skillName)
		if err := validateStoreTargetPath(storeRoot, targetPath); err != nil {
			return err
		}
		canonicalTarget, err := canonicalPath(targetPath)
		if err != nil {
			return fmt.Errorf("resolve target path %q: %w", targetPath, err)
		}
		for i, existing := range canonicalTargets {
			if pathContains(existing, canonicalTarget) || pathContains(canonicalTarget, existing) {
				return fmt.Errorf("target paths %q and %q overlap", filepath.Join(targets[i], skillName), targetPath)
			}
		}
		canonicalTargets = append(canonicalTargets, canonicalTarget)
	}
	return nil
}

func validateStoreTargetPath(storeRoot, targetPath string) error {
	canonicalStore, err := canonicalStoreRoot(storeRoot)
	if err != nil {
		return fmt.Errorf("resolve store path %q: %w", storeRoot, err)
	}
	storeLocation, err := canonicalPath(storeRoot)
	if err != nil {
		return fmt.Errorf("resolve store path %q: %w", storeRoot, err)
	}
	canonicalTarget, err := canonicalPath(targetPath)
	if err != nil {
		return fmt.Errorf("resolve target path %q: %w", targetPath, err)
	}
	for _, storePath := range []string{canonicalStore, storeLocation} {
		if pathContains(storePath, canonicalTarget) || pathContains(canonicalTarget, storePath) {
			return fmt.Errorf("target path %q overlaps central store path %q", targetPath, storeRoot)
		}
	}
	return nil
}

func canonicalStoreRoot(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err == nil {
		return filepath.Clean(resolved), nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	info, lstatErr := os.Lstat(absolute)
	if lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("resolve dangling store root symlink %q: %w", absolute, err)
	}
	if lstatErr != nil && !os.IsNotExist(lstatErr) {
		return "", lstatErr
	}
	return canonicalPath(absolute)
}

func canonicalPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	name := filepath.Base(absolute)
	current := filepath.Dir(absolute)
	var missing []string
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if os.IsNotExist(err) {
			info, lstatErr := os.Lstat(current)
			if lstatErr == nil && info.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("resolve dangling symlink %q: %w", current, err)
			}
			if lstatErr != nil && !os.IsNotExist(lstatErr) {
				return "", lstatErr
			}
		}
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, missing[i])
			}
			return filepath.Clean(filepath.Join(resolved, name)), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return filepath.Clean(absolute), nil
		}
		missing = append(missing, filepath.Base(current))
		current = parent
	}
}

func pathContains(parent, path string) bool {
	relative, err := filepath.Rel(parent, path)
	return err == nil && (relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))))
}

func validateScopedPath(storeRoot, storePath, targetRoot, targetPath string) error {
	if rel, err := filepath.Rel(storeRoot, storePath); err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("store path %q escapes store root", storePath)
	}
	if rel, err := filepath.Rel(targetRoot, targetPath); err != nil || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("target path %q escapes target root", targetPath)
	}
	return nil
}

func printApplyPlan(writer io.Writer, cfg *config.Config) {
	type planEntry struct {
		repo   string
		skills []string
	}
	install := make([]planEntry, 0)
	uninstall := make([]planEntry, 0)
	for _, repository := range cfg.Skills {
		var installSkills, uninstallSkills []string
		for _, entry := range repository.Skills {
			if entry.State == "uninstalled" {
				uninstallSkills = append(uninstallSkills, entry.Name)
			} else {
				installSkills = append(installSkills, entry.Name)
			}
		}
		if len(installSkills) > 0 {
			install = append(install, planEntry{repo: repository.Repo, skills: installSkills})
		}
		if len(uninstallSkills) > 0 {
			uninstall = append(uninstall, planEntry{repo: repository.Repo, skills: uninstallSkills})
		}
	}
	if len(install) == 0 && len(uninstall) == 0 {
		return
	}
	if len(install) > 0 {
		printHeading(writer, "Skills to install")
		for _, entry := range install {
			_, _ = fmt.Fprintf(writer, "  - Repository: %s\n", entry.repo)
			_, _ = fmt.Fprintln(writer, "    - Skills:")
			for _, skill := range entry.skills {
				_, _ = fmt.Fprintf(writer, "      - %s\n", skill)
			}
		}
	}
	if len(uninstall) > 0 {
		printHeading(writer, "Skills to uninstall")
		for _, entry := range uninstall {
			_, _ = fmt.Fprintf(writer, "  - Repository: %s\n", entry.repo)
			_, _ = fmt.Fprintln(writer, "    - Skills:")
			for _, skill := range entry.skills {
				_, _ = fmt.Fprintf(writer, "      - %s\n", skill)
			}
		}
	}
}

func confirmApply(reader io.Reader, writer io.Writer) bool {
	_, _ = fmt.Fprint(writer, "Apply configured skill changes? [y/N] ")
	line, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil {
		return false
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes"
}

type commandOptions struct {
	repo            string
	providerType    string
	providerBaseURL string
	skill           string
	skillBasePath   string
	skillDirs       string
	agents          string
	installMode     string
	assumeYes       bool
	debug           bool
	dryRun          bool
	overwrite       bool
	prune           bool
}

func directCommandFlags(overwrite bool) []cli.Flag {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "repo", Usage: "Repository path or provider repository name"},
		&cli.StringFlag{Name: "provider-type", Usage: "Provider type: github, local, or custom"},
		&cli.StringFlag{Name: "provider-base-url", Usage: "Base URL for a custom provider"},
		&cli.StringFlag{Name: "skill", Usage: "Skill name or '*' for all; defaults to configured repository skills"},
		&cli.StringFlag{Name: "skill-base-path", Usage: "Path to skills in the repository"},
		&cli.StringFlag{Name: "skill-dirs", Usage: "Comma-separated target skill directories"},
		&cli.StringFlag{Name: "agents", Aliases: []string{"a"}, Usage: "Comma-separated configured agent names"},
		&cli.StringFlag{Name: "install-mode", Usage: "Install target mode: universal-only or agent-specific"},
		&cli.BoolFlag{Name: "prune", Usage: "Remove managed symlinks left in directories the effective mode excludes"},
		&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Skip confirmation"},
		&cli.BoolFlag{Name: "debug", Aliases: []string{"d"}, Usage: "Emit debug logs"},
		&cli.BoolFlag{Name: "dry-run", Usage: "Report changes without modifying files"},
	}
	if overwrite {
		flags = append(flags, &cli.BoolFlag{Name: "overwrite", Usage: "Overwrite existing skills and symlinks"})
	}
	return flags
}

func optionsFromContext(c *cli.Context) commandOptions {
	return commandOptions{
		repo:            c.String("repo"),
		providerType:    c.String("provider-type"),
		providerBaseURL: c.String("provider-base-url"),
		skill:           c.String("skill"),
		skillBasePath:   c.String("skill-base-path"),
		skillDirs:       c.String("skill-dirs"),
		agents:          c.String("agents"),
		installMode:     c.String("install-mode"),
		assumeYes:       c.Bool("yes"),
		debug:           c.Bool("debug"),
		dryRun:          c.Bool("dry-run"),
		overwrite:       c.Bool("overwrite"),
		prune:           c.Bool("prune"),
	}
}

func install(c *cli.Context) error {
	opts := optionsFromContext(c)
	logger := commandLogger(c, opts.debug)
	logger.Info("starting install")
	cfg, err := loadOptionalConfig()
	if err != nil {
		return err
	}
	repository, entries, err := resolveSelection(opts, cfg, true)
	if err != nil {
		return err
	}
	mode, modeSource, err := resolveRunTargets(opts.skillDirs, opts.agents, opts.installMode, cfg)
	if err != nil {
		return err
	}
	if opts.dryRun {
		printModeLine(commandWriter(c), mode, modeSource)
	}

	var outcomes []operationOutcome
	valid := entries[:0]
	for _, entry := range entries {
		if err := validateDirectSelection(repository, entry); err != nil {
			outcomes = append(outcomes, operationOutcome{Operation: "install", Skill: entry.Name, Repository: repository.Repo, Action: actionFailed, Err: err})
		} else {
			valid = append(valid, entry)
		}
	}
	entries = valid
	if len(entries) == 0 {
		failed := logSummary(commandWriter(c), "install", outcomes)
		return fmt.Errorf("install completed with %d failed operation(s)", failed)
	}
	storeRoot, err := storeRoot()
	if err != nil {
		return err
	}
	provider := repository.EffectiveProvider()
	sourceLocation := repositorySource(repository.Repo, provider)
	progress := newTaskProgress(commandWriter(c))
	defer progress.wait()
	var lastBar *mpb.Bar
	if provider.Type != "local" {
		lastBar = progress.addSpinner("Clone repo: "+repository.Repo, nil)
	}
	workspace, err := source.Obtain(repository.Repo, provider)
	completeTask(lastBar)
	if err != nil {
		progress.wait()
		for _, entry := range entries {
			plan, _ := planForSkill(opts.skillDirs, opts.agents, entry, cfg, opts.installMode)
			outcomes = append(outcomes, operationOutcome{Operation: "install", Skill: entry.Name, State: "installed", Action: actionFailed, Repository: repository.Repo, Source: sourceLocation, Path: config.JoinBase(entry.BasePath, entry.Name), Targets: plan.Dirs, Mode: string(mode), ModeSource: modeSource, DryRun: opts.dryRun, Err: err})
		}
		logSummary(commandWriter(c), "install", outcomes)
		return err
	}
	defer func() { _ = workspace.Cleanup() }()
	resolution := source.ResolveSkills(workspace.Path, entries)
	if len(resolution.Skills) == 0 && len(resolution.Failures) == 0 && len(outcomes) == 0 {
		return fmt.Errorf("no skills selected for %q", repository.Repo)
	}
	for _, failure := range resolution.Failures {
		plan, _ := planForSkill(opts.skillDirs, opts.agents, failure.Entry, cfg, opts.installMode)
		outcomes = append(outcomes, operationOutcome{
			Operation:  "install",
			Skill:      failure.Entry.Name,
			Action:     actionFailed,
			Repository: repository.Repo,
			Source:     sourceLocation,
			Path:       config.JoinBase(failure.Entry.BasePath, failure.Entry.Name),
			Targets:    plan.Dirs,
			Mode:       string(mode),
			ModeSource: modeSource,
			DryRun:     opts.dryRun,
			Err:        failure.Err,
		})
	}
	if len(resolution.Skills) == 0 && len(outcomes) > 0 {
		failed := logSummary(commandWriter(c), "install", outcomes)
		return fmt.Errorf("install completed with %d failed operation(s)", failed)
	}
	if err := confirm(c, opts, fmt.Sprintf("install %d skill(s)", len(resolution.Skills))); err != nil {
		if len(outcomes) > 0 {
			logSummary(commandWriter(c), "install", outcomes)
		}
		return err
	}
	pathsByName := make(map[string]string)
	conflicts := make(map[string]bool)
	for _, resolved := range resolution.Skills {
		name := resolved.Entry.Name
		if path, ok := pathsByName[name]; ok && path != resolved.Path {
			conflicts[name] = true
		} else {
			pathsByName[name] = resolved.Path
		}
	}
	seen := make(map[string]bool)
	for _, resolved := range resolution.Skills {
		name := resolved.Entry.Name
		if seen[name] {
			continue
		}
		seen[name] = true
		if conflicts[name] {
			outcomes = append(outcomes, operationOutcome{Operation: "install", Skill: name, Repository: repository.Repo, Action: actionFailed, Err: fmt.Errorf("conflicting source paths for skill %q", name)})
			continue
		}
		plan, err := planForSkill(opts.skillDirs, opts.agents, resolved.Entry, cfg, opts.installMode)
		if err != nil {
			outcomes = append(outcomes, operationOutcome{Operation: "install", Skill: name, State: "installed", Repository: repository.Repo, Source: sourceLocation, Path: relativeRepositoryPath(workspace.Path, resolved.Path), Action: actionFailed, Mode: string(mode), ModeSource: modeSource, DryRun: opts.dryRun, Err: err})
			continue
		}
		outcome, nextBar := installSkill(logger, opts, cfg, storeRoot, plan, repository.Repo, sourceLocation, relativeRepositoryPath(workspace.Path, resolved.Path), resolved, progress, lastBar)
		lastBar = nextBar
		outcomes = append(outcomes, outcome)
	}
	progress.wait()
	failed := logSummary(commandWriter(c), "install", outcomes)
	if failed > 0 {
		return fmt.Errorf("install completed with %d failed operation(s)", failed)
	}
	logger.Info("finished install")
	return nil
}

func installSkill(logger *slog.Logger, opts commandOptions, cfg *config.Config, storeRoot string, plan targetdirs.Plan, repository, sourceLocation, inRepoPath string, resolved source.ResolvedSkill, progress *taskProgress, after *mpb.Bar) (operationOutcome, *mpb.Bar) {
	targets := plan.Dirs
	outcome := operationOutcome{
		Operation:  "install",
		Skill:      resolved.Entry.Name,
		State:      "installed",
		Repository: repository,
		Source:     sourceLocation,
		Path:       inRepoPath,
		Targets:    targets,
		Mode:       string(plan.Mode),
		ModeSource: plan.ModeSource,
		DryRun:     opts.dryRun,
	}
	storePath := filepath.Join(storeRoot, resolved.Entry.Name)
	if err := validateStoreTargetPaths(storeRoot, resolved.Entry.Name, targets); err != nil {
		outcome.Action = actionFailed
		outcome.Err = err
		return outcome, after
	}
	logger.Debug("evaluating skill copy", "skill", resolved.Entry.Name, "source", resolved.Path, "store", storePath)
	if opts.dryRun {
		outcome.Action = actionInstalled
		logger.Info("dry-run: would copy skill", "skill", resolved.Entry.Name, "store", storePath)
		for _, target := range targets {
			logger.Info("dry-run: would link skill", "skill", resolved.Entry.Name, "target", filepath.Join(target, resolved.Entry.Name))
		}
		stale, _, err := reconcileExcludedLinks(storeRoot, resolved.Entry.Name, cfg, plan, false)
		if err != nil {
			outcome.Action = actionFailed
			outcome.Err = fmt.Errorf("inspect excluded links for %q: %w", resolved.Entry.Name, err)
			return outcome, after
		}
		outcome.StaleLinks = stale
		return outcome, after
	}
	installBar := progress.add("Install skill: "+resolved.Entry.Name, after)
	symlinkBars := symlinkTaskBars(progress, targets, resolved.Entry.Name, installBar)
	lastBar := lastTaskBar(symlinkBars, installBar)
	storeChanged, err := store.StoreSkill(resolved.Path, storePath, opts.overwrite)
	completeTask(installBar)
	if err != nil {
		abortTasks(symlinkBars)
		outcome.Action = actionFailed
		outcome.Err = fmt.Errorf("store skill %q: %w", resolved.Entry.Name, err)
		return outcome, lastBar
	}
	if err := validateStoreTargetPaths(storeRoot, resolved.Entry.Name, targets); err != nil {
		abortTasks(symlinkBars)
		outcome.Action = actionFailed
		outcome.Err = err
		return outcome, lastBar
	}
	logger.Debug("copy decision complete", "skill", resolved.Entry.Name, "changed", storeChanged)
	linkChanged, err := linkTargets(logger, storeRoot, storePath, resolved.Entry.Name, targets, symlinkBars, &outcome, opts.overwrite)
	if err != nil {
		outcome.Action = actionFailed
		outcome.Err = fmt.Errorf("link skill %q: %w", resolved.Entry.Name, err)
		return outcome, lastBar
	}
	stale, pruned, err := reconcileExcludedLinks(storeRoot, resolved.Entry.Name, cfg, plan, opts.prune)
	if err != nil {
		outcome.Action = actionFailed
		outcome.Err = fmt.Errorf("inspect excluded links for %q: %w", resolved.Entry.Name, err)
		return outcome, lastBar
	}
	outcome.StaleLinks = stale
	outcome.DeletedLinks = append(outcome.DeletedLinks, pruned...)
	if storeChanged || linkChanged {
		outcome.Action = actionInstalled
	} else {
		outcome.Action = actionSkipped
	}
	return outcome, lastBar
}

func uninstall(c *cli.Context) error {
	opts := optionsFromContext(c)
	logger := commandLogger(c, opts.debug)
	logger.Info("starting uninstall")
	cfg, err := loadOptionalConfig()
	if err != nil {
		return err
	}
	repository, entries, err := resolveSelection(opts, cfg, false)
	if err != nil {
		return err
	}
	mode, modeSource, err := resolveRunTargets(opts.skillDirs, opts.agents, opts.installMode, cfg)
	if err != nil {
		return err
	}
	storeRoot, err := storeRoot()
	if err != nil {
		return err
	}
	if opts.dryRun {
		printModeLine(commandWriter(c), mode, modeSource)
	}
	var selected []config.SkillEntry
	var outcomes []operationOutcome
	var workspace *source.Workspace
	for _, entry := range entries {
		if err := validateDirectSelection(repository, entry); err != nil {
			outcomes = append(outcomes, operationOutcome{Operation: "uninstall", Skill: entry.Name, Repository: repository.Repo, Action: actionFailed, Err: err})
			continue
		}
		if entry.Name != "*" {
			selected = append(selected, entry)
			continue
		}
		if strings.TrimSpace(repository.Repo) == "" {
			return errors.New("repository is required for wildcard uninstall")
		}
		if workspace == nil {
			workspace, err = source.Obtain(repository.Repo, repository.EffectiveProvider())
			if err != nil {
				outcomes = append(outcomes, operationOutcome{Operation: "uninstall", Skill: entry.Name, Repository: repository.Repo, Action: actionFailed, Err: err})
				continue
			}
			defer func() { _ = workspace.Cleanup() }()
		}
		resolution := source.ResolveSkills(workspace.Path, []config.SkillEntry{entry})
		for _, failure := range resolution.Failures {
			outcomes = append(outcomes, operationOutcome{Operation: "uninstall", Skill: failure.Entry.Name, Repository: repository.Repo, Action: actionFailed, Err: failure.Err})
		}
		for _, skill := range resolution.Skills {
			selected = append(selected, skill.Entry)
		}
	}
	if len(selected) == 0 && len(outcomes) == 0 {
		return fmt.Errorf("no skills selected for %q", repository.Repo)
	}
	if len(selected) == 0 && len(outcomes) > 0 {
		failed := logSummary(commandWriter(c), "uninstall", outcomes)
		return fmt.Errorf("uninstall completed with %d failed operation(s)", failed)
	}
	if err := confirm(c, opts, fmt.Sprintf("uninstall %d skill(s)", len(selected))); err != nil {
		if len(outcomes) > 0 {
			logSummary(commandWriter(c), "uninstall", outcomes)
		}
		return err
	}
	sourceLocation := ""
	if strings.TrimSpace(repository.Repo) != "" {
		sourceLocation = repositorySource(repository.Repo, repository.EffectiveProvider())
	}
	for _, entry := range selected {
		storePath, err := storePathFor(entry.Name)
		if err != nil {
			return err
		}
		plan, err := planForSkill(opts.skillDirs, opts.agents, entry, cfg, opts.installMode)
		if err != nil {
			outcomes = append(outcomes, operationOutcome{Operation: "uninstall", Skill: entry.Name, Repository: repository.Repo, Action: actionFailed, Mode: string(mode), ModeSource: modeSource, DryRun: opts.dryRun, Err: err})
			continue
		}
		outcome := operationOutcome{
			Operation: "uninstall", Skill: entry.Name, State: "uninstalled",
			Repository: repository.Repo, Source: sourceLocation,
			Targets: plan.Dirs, Mode: string(plan.Mode), ModeSource: plan.ModeSource, DryRun: opts.dryRun,
		}
		if sourceLocation != "" {
			outcome.Path = config.JoinBase(entry.BasePath, entry.Name)
		}
		if opts.dryRun {
			logger.Info("dry-run: would unlink skill", "skill", entry.Name, "targets", strings.Join(plan.Dirs, ","))
			logger.Info("dry-run: would remove stored skill", "skill", entry.Name, "store", storePath)
			if len(plan.Dirs) == 0 {
				logger.Info("dry-run: universal-only mode, no target directories", "skill", entry.Name)
			}
			stale, _, err := reconcileExcludedLinks(storeRoot, entry.Name, cfg, plan, false)
			if err != nil {
				outcome.Action = actionFailed
				outcome.Err = err
			} else {
				outcome.Action = actionUninstalled
				outcome.StaleLinks = stale
			}
		} else {
			outcome.Action, outcome.Err = removeSkill(logger, storeRoot, storePath, entry.Name, cfg, plan, &outcome, opts.prune)
		}
		outcomes = append(outcomes, outcome)
	}
	failed := logSummary(commandWriter(c), "uninstall", outcomes)
	if failed > 0 {
		return fmt.Errorf("uninstall completed with %d failed operation(s)", failed)
	}
	logger.Info("finished uninstall")
	return nil
}

// applyConfigPath returns the configuration path for apply: the default
// config.yaml when the flag is absent, otherwise the resolved --config value.
// A flag that is present but blank is rejected rather than treated as absent.
func applyConfigPath(c *cli.Context) (string, error) {
	if !c.IsSet("config") {
		return defaultConfigPath, nil
	}
	path, err := config.ResolvePath(c.String("config"))
	if err != nil {
		return "", fmt.Errorf("--config: %w", err)
	}
	return path, nil
}

func loadOptionalConfig() (*config.Config, error) {
	if _, err := os.Stat(defaultConfigPath); os.IsNotExist(err) {
		return &config.Config{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("inspect %s: %w", defaultConfigPath, err)
	}
	return config.Load(defaultConfigPath)
}

func resolveSelection(opts commandOptions, cfg *config.Config, requireRepository bool) (config.Repository, []config.SkillEntry, error) {
	var matched *config.Repository
	if !requireRepository && opts.repo == "" && opts.skill != "" && opts.skill != "*" && len(cfg.Skills) > 1 {
		cfg = &config.Config{}
	}
	for i := range cfg.Skills {
		if opts.repo == "" || cfg.Skills[i].Repo == opts.repo {
			if matched != nil {
				return config.Repository{}, nil, errors.New("repository is ambiguous; provide --repo")
			}
			matched = &cfg.Skills[i]
		}
	}

	repository := config.Repository{Repo: opts.repo}
	if matched != nil {
		repository = *matched
	}
	if requireRepository && strings.TrimSpace(repository.Repo) == "" {
		return config.Repository{}, nil, errors.New("repository is required (use --repo or configure exactly one repository)")
	}
	provider := repository.EffectiveProvider()
	if opts.providerType != "" {
		provider.Type = opts.providerType
		if opts.providerBaseURL == "" {
			provider.BaseURL = ""
		}
	}
	if opts.providerBaseURL != "" {
		provider.BaseURL = opts.providerBaseURL
	}
	provider.Normalize()
	repository.Provider = &provider
	if err := config.Validate(&config.Config{Skills: []config.Repository{repository}}); err != nil {
		return config.Repository{}, nil, err
	}

	var entries []config.SkillEntry
	if opts.skill != "" {
		entry := config.SkillEntry{Name: opts.skill}
		if matched != nil {
			found := false
			for _, configured := range matched.Skills {
				if configured.Name == opts.skill {
					if found && opts.skillBasePath == "" && config.JoinBase(entry.BasePath, entry.Name) != config.JoinBase(configured.BasePath, configured.Name) {
						return config.Repository{}, nil, fmt.Errorf("skill %q has ambiguous configured base paths; use --skill-base-path", opts.skill)
					}
					entry = configured
					found = true
				}
			}
		}
		entries = []config.SkillEntry{entry}
	} else if matched != nil {
		entries = append(entries, matched.Skills...)
	}
	if len(entries) == 0 {
		return config.Repository{}, nil, errors.New("skill is required (use --skill or configure repository skills)")
	}
	for i := range entries {
		if opts.skillBasePath != "" {
			entries[i].BasePath = opts.skillBasePath
		}
	}
	return repository, entries, nil
}

func validateDirectSelection(repository config.Repository, entry config.SkillEntry) error {
	if strings.TrimSpace(entry.Name) == "" || filepath.IsAbs(entry.Name) || filepath.Clean(entry.Name) != entry.Name || entry.Name == "." || entry.Name == ".." || strings.Contains(entry.Name, string(filepath.Separator)) {
		return fmt.Errorf("skill name %q must be a single directory name", entry.Name)
	}
	if entry.State == "" {
		entry.State = "installed"
	}
	return config.Validate(&config.Config{Skills: []config.Repository{{Repo: repository.Repo, Provider: repository.Provider, Skills: []config.SkillEntry{entry}}}})
}

func storeRoot() (string, error) {
	if root := os.Getenv("SKILL_MANAGER_STORE_DIR"); root != "" {
		return filepath.Abs(root)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".agents", "skills"), nil
}

func storePathFor(skill string) (string, error) {
	root, err := storeRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, skill), nil
}

func repositorySource(repo string, provider config.Provider) string {
	if provider.Type == "local" {
		return repo
	}
	return source.ResolveURL(repo, provider)
}

func relativeRepositoryPath(root, path string) string {
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		canonicalRoot = root
	}
	canonicalPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		canonicalPath = path
	}
	rel, err := filepath.Rel(canonicalRoot, canonicalPath)
	if err != nil {
		return ""
	}
	return rel
}

func actionForState(state string) string {
	if state == "uninstalled" {
		return actionUninstalled
	}
	return actionInstalled
}

func normalizeSkillState(state string) string {
	if strings.TrimSpace(state) == "" {
		return "installed"
	}
	return state
}

func linkTargets(logger *slog.Logger, storeRoot, storePath, skillName string, targets []string, bars []*mpb.Bar, outcome *operationOutcome, overwrite bool) (bool, error) {
	changedAny := false
	var firstErr error
	for i, target := range targets {
		linkPath := filepath.Join(target, skillName)
		logger.Debug("evaluating skill link", "skill", skillName, "link", linkPath)
		if err := validateStoreTargetPath(storeRoot, linkPath); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", target, err)
			}
			completeTask(bars[i])
			continue
		}
		changed, err := store.LinkSkill(storePath, linkPath, overwrite)
		completeTask(bars[i])
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", target, err)
			}
		} else {
			changedAny = changedAny || changed
			if changed {
				outcome.CreatedLinks = append(outcome.CreatedLinks, linkPath)
			}
			logger.Debug("link decision complete", "skill", skillName, "changed", changed)
		}
	}
	return changedAny, firstErr
}

// removeSkill removes one skill's stored copy and its links. Links left in
// directories outside the plan are reported, and removed only when prune is
// requested; while one remains the stored copy is kept so the leftover link
// never dangles.
func removeSkill(logger *slog.Logger, storeRoot, storePath, skillName string, cfg *config.Config, plan targetdirs.Plan, outcome *operationOutcome, prune bool) (string, error) {
	stale, pruned, err := reconcileExcludedLinks(storeRoot, skillName, cfg, plan, prune)
	if err != nil {
		return actionFailed, err
	}
	outcome.StaleLinks = stale
	outcome.DeletedLinks = append(outcome.DeletedLinks, pruned...)
	if len(stale) > 0 {
		return actionFailed, fmt.Errorf("configured link %q still references stored skill; pass --prune to remove it or include its agent", stale[0].Link)
	}
	removed, err := unlinkTargets(logger, storePath, skillName, plan.Dirs, outcome)
	if err != nil {
		return actionFailed, err
	}
	_, err = os.Lstat(storePath)
	if err != nil && !os.IsNotExist(err) {
		return actionFailed, fmt.Errorf("inspect stored skill %q: %w", storePath, err)
	}
	exists := err == nil
	if err := store.RemoveSkill(storePath); err != nil {
		return actionFailed, fmt.Errorf("remove stored skill %q: %w", storePath, err)
	}
	if removed || exists {
		return actionUninstalled, nil
	}
	return actionSkipped, nil
}

func unlinkTargets(logger *slog.Logger, storePath, skillName string, targets []string, outcome *operationOutcome) (bool, error) {
	changedAny := false
	var firstErr error
	for _, target := range targets {
		linkPath := filepath.Join(target, skillName)
		logger.Debug("evaluating skill unlink", "skill", skillName, "link", linkPath)
		changed, err := store.UnlinkManagedSkill(storePath, linkPath)
		if err != nil {
			// A path that is not a managed symlink for this store is not a
			// failure: skip it and continue unlinking every managed symlink
			// before the store copy is removed.
			if errors.Is(err, store.ErrPathConflict) {
				logger.Debug("skipping unmanaged path", "skill", skillName, "link", linkPath)
				continue
			}
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", target, err)
			}
			continue
		}
		changedAny = changedAny || changed
		if changed {
			outcome.DeletedLinks = append(outcome.DeletedLinks, linkPath)
		}
		logger.Debug("unlink decision complete", "skill", skillName, "changed", changed)
	}
	return changedAny, firstErr
}

// resolveRunTargets validates the effective install target mode for a whole
// invocation and, under agent-specific mode, that at least one directory is
// usable before any filesystem change.
func resolveRunTargets(skillDirs, agents, flagMode string, cfg *config.Config) (targetdirs.Mode, string, error) {
	mode, source, err := targetdirs.ResolveMode(flagMode, cfg)
	if err != nil {
		return "", "", err
	}
	if mode == targetdirs.ModeUniversalOnly {
		// No link is created, but a typo in --agents or --skill-dirs must still
		// fail instead of being silently ignored.
		if _, err := targetdirs.Resolve(skillDirs, agents, cfg); err != nil {
			return "", "", err
		}
		return mode, source, nil
	}
	if _, err := targetdirs.ResolveFor(skillDirs, agents, nil, cfg, flagMode); err != nil {
		return "", "", err
	}
	return mode, source, nil
}

// planForSkill resolves one skill's target directories, applying its exclusions.
func planForSkill(skillDirs, agents string, entry config.SkillEntry, cfg *config.Config, flagMode string) (targetdirs.Plan, error) {
	return targetdirs.ResolveFor(skillDirs, agents, entry.ExcludedDirs, cfg, flagMode)
}

// reconcileExcludedLinks finds managed symlinks for skillName in configured
// directories the plan does not target. Each one is reported, and removed only
// when prune is requested. User-owned paths are never touched.
func reconcileExcludedLinks(storeRoot, skillName string, cfg *config.Config, plan targetdirs.Plan, prune bool) (stale []staleLink, deleted []string, err error) {
	configured, err := targetdirs.Resolve("", "", cfg)
	if err != nil {
		return nil, nil, err
	}
	targeted := make(map[string]bool, len(plan.Dirs))
	for _, dir := range plan.Dirs {
		targeted[filepath.Clean(dir)] = true
	}
	storePath := filepath.Join(storeRoot, skillName)
	for _, dir := range configured {
		if targeted[filepath.Clean(dir)] {
			continue
		}
		link := filepath.Join(dir, skillName)
		managed, err := store.ManagedLink(storePath, link)
		if err != nil {
			return stale, deleted, err
		}
		if !managed {
			continue
		}
		if !prune {
			stale = append(stale, staleLink{Link: link, Destination: filepath.Clean(storePath)})
			continue
		}
		removed, err := store.UnlinkManagedSkill(storePath, link)
		if err != nil {
			return stale, deleted, err
		}
		if removed {
			deleted = append(deleted, link)
		}
	}
	return stale, deleted, nil
}

// printModeLine states the effective mode and where it came from.
func printModeLine(w io.Writer, mode targetdirs.Mode, source string) {
	origin := source
	switch source {
	case targetdirs.ModeSourceFlag:
		origin = "from --install-mode"
	case targetdirs.ModeSourceConfig:
		origin = "from config.yaml install_mode"
	case targetdirs.ModeSourceDefault:
		origin = "default"
	}
	_, _ = fmt.Fprintf(w, "Target mode: %s (%s)\n", mode, origin)
}

func logSummary(writer io.Writer, operation string, outcomes []operationOutcome) int {
	failed := 0
	type repositorySummary struct {
		name   string
		skills []string
	}
	groupIndex := func(groups *[]repositorySummary, name string) int {
		for i := range *groups {
			if (*groups)[i].name == name {
				return i
			}
		}
		*groups = append(*groups, repositorySummary{name: name})
		return len(*groups) - 1
	}
	addOutcome := func(groups, pruned *[]repositorySummary, outcome operationOutcome, uninstall bool) {
		repository := outcome.Repository
		if repository == "" {
			repository = "local store"
		}
		index := groupIndex(groups, repository)
		name := outcome.Skill
		if name == "" {
			name = "repository operation"
		}
		detail := outcome.Action
		if outcome.Err != nil {
			detail += ": " + outcome.Err.Error()
		}
		item := fmt.Sprintf("%s (%s)", name, detail)
		for _, path := range outcome.CreatedLinks {
			item += "\n        - symlink created: " + path
		}
		deletions := outcome.DeletedLinks
		if !uninstall {
			// Links deleted while installing come from pruning an earlier mode's
			// links; they belong to their own report section, not to the install.
			if len(deletions) > 0 {
				pruneIndex := groupIndex(pruned, repository)
				for _, path := range deletions {
					(*pruned)[pruneIndex].skills = append((*pruned)[pruneIndex].skills, "symlink deleted: "+path)
				}
			}
			deletions = nil
		}
		for _, path := range deletions {
			item += "\n        - symlink deleted: " + path
		}
		for _, link := range outcome.StaleLinks {
			item += "\n        - stale symlink (excluded by mode): " + link.Link + " -> " + link.Destination
		}
		if outcome.DryRun {
			verb := "link"
			if uninstall {
				verb = "unlink"
			}
			switch {
			case outcome.Mode == string(targetdirs.ModeUniversalOnly):
				item += "\n        - no target directories (store copy only)"
			case len(outcome.Targets) == 0:
				item += "\n        - no target directories"
			default:
				for _, target := range outcome.Targets {
					item += "\n        - would " + verb + ": " + filepath.Join(target, name)
				}
			}
		}
		(*groups)[index].skills = append((*groups)[index].skills, item)
	}

	var installed, skippedInstalled, uninstalled, skippedUninstalled, pruned []repositorySummary
	for _, outcome := range outcomes {
		if outcome.Action == actionFailed {
			failed++
		}
		state := normalizeSkillState(outcome.State)
		uninstall := operation == "uninstall" || state == "uninstalled"
		switch {
		case uninstall && outcome.Action == actionSkipped:
			addOutcome(&skippedUninstalled, &pruned, outcome, true)
		case uninstall:
			addOutcome(&uninstalled, &pruned, outcome, true)
		case outcome.Action == actionSkipped:
			addOutcome(&skippedInstalled, &pruned, outcome, false)
		default:
			addOutcome(&installed, &pruned, outcome, false)
		}
	}
	printGroup := func(title string, groups []repositorySummary) {
		if len(groups) == 0 {
			return
		}
		printHeading(writer, title)
		for _, repository := range groups {
			_, _ = fmt.Fprintf(writer, "  - Repository: %s\n    - Skills:\n", repository.name)
			for _, skill := range repository.skills {
				_, _ = fmt.Fprintf(writer, "      - %s\n", skill)
			}
		}
	}
	printPruned := func(groups []repositorySummary) {
		if len(groups) == 0 {
			return
		}
		printHeading(writer, "Pruned symlinks")
		for _, repository := range groups {
			_, _ = fmt.Fprintf(writer, "  - Repository: %s\n", repository.name)
			for _, item := range repository.skills {
				_, _ = fmt.Fprintf(writer, "    - %s\n", item)
			}
		}
	}

	sections := []struct {
		title  string
		groups []repositorySummary
	}{
		{"Installed skills", installed},
		{"Skills to install but skipped (already installed)", skippedInstalled},
		{"Uninstalled skills", uninstalled},
		{"Skills to uninstall but skipped (already uninstalled)", skippedUninstalled},
	}
	for _, section := range sections {
		printGroup(section.title, section.groups)
	}
	printPruned(pruned)
	_, _ = fmt.Fprintf(writer, "Completed %d operation(s); %d failed.\n", len(outcomes), failed)
	return failed
}

func confirm(c *cli.Context, opts commandOptions, action string) error {
	if opts.dryRun || opts.assumeYes {
		return nil
	}
	writer := commandWriter(c)
	_, _ = fmt.Fprintf(writer, "Proceed to %s? [y/N]: ", action)
	reader := c.App.Reader
	if reader == nil {
		reader = os.Stdin
	}
	answer, err := bufio.NewReader(reader).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("read confirmation: %w", err)
	}
	if strings.EqualFold(strings.TrimSpace(answer), "y") || strings.EqualFold(strings.TrimSpace(answer), "yes") {
		return nil
	}
	return errors.New("operation cancelled")
}

func commandLogger(_ *cli.Context, _ bool) *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func printHeading(writer io.Writer, title string) {
	_, _ = fmt.Fprintln(writer)
	_, _ = fmt.Fprintln(writer, colorizeHeading(title))
}

// colorizeHeading highlights a section heading for terminal output.
func colorizeHeading(title string) string {
	return "\033[1;36m" + title + "\033[0m"
}

func commandWriter(c *cli.Context) io.Writer {
	if c.App.Writer != nil {
		return c.App.Writer
	}
	return os.Stdout
}
