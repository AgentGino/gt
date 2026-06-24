package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/agentgino/gt/internal/ai"
	"github.com/agentgino/gt/internal/config"
	gitpkg "github.com/agentgino/gt/internal/git"
	"github.com/agentgino/gt/internal/logger"
	"github.com/agentgino/gt/internal/tui"
)

var Version = "dev"

func main() {
	var verbose bool
	rootCmd := &cobra.Command{
		Use:     "gt",
		Short:   "AI-powered git commit tool",
		Long:    "gt uses AI via OpenRouter to generate per-file commit messages with a TUI interface.",
		Version: Version,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			verbose, _ = cmd.Flags().GetBool("verbose")
			logger.Init(verbose)
		},
	}

	rootCmd.PersistentFlags().BoolP("verbose", "v", false, "Enable verbose logging")

	rootCmd.AddCommand(setupCmd(), initCmd(), statusCmd(), modelsCmd())

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func setupCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Configure OpenRouter API key and select a model",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}

			fmt.Print("Enter your OpenRouter API key: ")
			var apiKey string
			if _, err := fmt.Scanln(&apiKey); err != nil {
				return fmt.Errorf("reading api key: %w", err)
			}
			apiKey = strings.TrimSpace(apiKey)
			if len(apiKey) < 8 {
				return fmt.Errorf("api key too short — check your OpenRouter dashboard for the full key")
			}
			cfg.APIKey = apiKey

			fmt.Println("Fetching models from OpenRouter...")
			client := ai.NewClient(apiKey, "")
			models, err := client.ListModels(context.Background())
			if err != nil {
				return fmt.Errorf("fetching models: %w", err)
			}

			selector := tui.NewModelSelect(models)
			p := tea.NewProgram(selector)
			finalModel, err := p.Run()
			if err != nil {
				return fmt.Errorf("running model selector: %w", err)
			}

			selected := finalModel.(tui.ModelSelectModel).Selected()
			if selected == "" {
				fmt.Println("No model selected, aborting.")
				return nil
			}

			cfg.Model = selected
			if err := config.Save(cfg); err != nil {
				return err
			}

			fmt.Printf("\n  Config saved to %s\n", config.Path())
			fmt.Printf("  API key: %s...%s\n", apiKey[:4], apiKey[len(apiKey)-4:])
			fmt.Printf("  Model:   %s\n", selected)
			return nil
		},
	}
}

func initCmd() *cobra.Command {
	var repoName string
	var public bool
	var useSSH bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize git repo and optionally create a GitHub remote",
		Long: `Initialize a git repository and optionally create a GitHub repository.

Examples:
  gt init                    # just git init in current folder
  gt init -r .               # git init + create GitHub repo with current folder name
  gt init -r my-project      # create new folder 'my-project', git init, create GitHub repo
  gt init -r org/my-project  # create under an organization
  gt init -r . --public      # create public repo (default: private)
  gt init -r . --ssh         # use SSH URL instead of HTTPS`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if repoName != "" && repoName != "." {
				if strings.Contains(repoName, "..") {
					return fmt.Errorf("invalid repo name: '..' not allowed")
				}
				if strings.HasPrefix(repoName, "/") || strings.HasSuffix(repoName, "/") {
					return fmt.Errorf("invalid repo name: cannot start or end with '/'")
				}
				if strings.Contains(repoName, " ") {
					return fmt.Errorf("invalid repo name: spaces not allowed")
				}
				invalidChars := []string{"\\", "\"", "'", "&", "!", "@", "#", "$", "%", "^", "*", "(", ")", "+", "=", "{", "}", "[", "]", "|", ";", ":", "<", ">", "?", "~", "`"}
				for _, c := range invalidChars {
					if strings.Contains(repoName, c) {
						return fmt.Errorf("invalid repo name: character '%s' not allowed", c)
					}
				}
			}

			if repoName != "" && !gitpkg.HasGhCLI() {
				return fmt.Errorf("GitHub CLI (gh) is not installed or not authenticated\n  install: https://cli.github.com\n  then run: gh auth login")
			}

			targetDir := "."
			actualRepoName := repoName

			if repoName == "" {
				if err := gitInitInDir(".", "current folder"); err != nil {
					return err
				}
				fmt.Println("\n  tip: use -r . to create a GitHub repo with current folder name")
				fmt.Println("       use -r <name> to create a new folder with GitHub repo")
				return nil
			}

			if repoName == "." {
				cwd, err := os.Getwd()
				if err != nil {
					return fmt.Errorf("getting current directory: %w", err)
				}
				actualRepoName = filepath.Base(cwd)
				targetDir = "."
			} else if !strings.Contains(repoName, "/") {
				if _, err := os.Stat(repoName); os.IsNotExist(err) {
					if err := os.MkdirAll(repoName, 0755); err != nil {
						return fmt.Errorf("creating directory %s: %w", repoName, err)
					}
					targetDir = repoName
				} else {
					targetDir = repoName
				}
			} else {
				parts := strings.SplitN(repoName, "/", 2)
				localName := parts[1]
				if _, err := os.Stat(localName); os.IsNotExist(err) {
					if err := os.MkdirAll(localName, 0755); err != nil {
						return fmt.Errorf("creating directory %s: %w", localName, err)
					}
				}
				targetDir = localName
			}

			absPath, err := filepath.Abs(targetDir)
			if err != nil {
				return fmt.Errorf("resolving path: %w", err)
			}

			if err := gitInitInDir(targetDir, filepath.Base(absPath)); err != nil {
				return err
			}

			visibility := "private"
			if public {
				visibility = "public"
			}
			fmt.Printf("  creating %s GitHub repo: %s\n", visibility, actualRepoName)

			repoURL, err := gitpkg.CreateGhRepo(actualRepoName, !public, useSSH)
			if err != nil {
				return err
			}

			if gitpkg.HasRemoteInDir(targetDir, "origin") {
				if err := gitpkg.SetRemoteURLInDir(targetDir, "origin", repoURL); err != nil {
					return err
				}
				fmt.Printf("  updated origin → %s\n", repoURL)
			} else {
				if err := gitpkg.AddRemoteInDir(targetDir, "origin", repoURL); err != nil {
					return err
				}
				fmt.Printf("  added origin → %s\n", repoURL)
			}

			if targetDir != "." {
				fmt.Printf("\n  cd %s && gt setup\n", targetDir)
			} else {
				fmt.Println("\n  ready! run 'gt setup' to configure AI, then 'gt status' to start committing")
			}
			return nil
		},
	}

	cmd.Flags().StringVarP(&repoName, "repo", "r", "", "GitHub repo name: '.' for current folder, or 'name'/'org/name' for new folder")
	cmd.Flags().BoolVar(&public, "public", false, "Create a public repo (default: private)")
	cmd.Flags().BoolVar(&useSSH, "ssh", false, "Use SSH URL instead of HTTPS (default: HTTPS)")

	return cmd
}

func gitInitInDir(dir, displayName string) error {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving directory: %w", err)
	}

	if gitpkg.IsRepoInDir(absDir) {
		fmt.Printf("  git repo already initialized in %s\n", displayName)
		return nil
	}

	if err := gitpkg.InitRepoInDir(absDir); err != nil {
		return err
	}
	fmt.Printf("  initialized git repository in %s\n", displayName)
	return nil
}

func statusCmd() *cobra.Command {
	var watchMode bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show changed files with AI-generated commit messages",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !gitpkg.IsRepo() {
				return fmt.Errorf("not a git repository — run 'gt init' first")
			}

			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if cfg.APIKey == "" || cfg.Model == "" {
				return fmt.Errorf("run 'gt setup' first to configure API key and model")
			}

			changes, err := gitpkg.Status()
			if err != nil {
				return err
			}
			if len(changes) == 0 && !watchMode {
				fmt.Println("Nothing to commit, working tree clean.")
				return nil
			}
			if len(changes) == 0 && watchMode {
				fmt.Println("Working tree clean — watching for changes...")
			}

			client := ai.NewClient(cfg.APIKey, cfg.Model)
			statusModel := tui.NewStatusModel(changes, client, cfg.Model, watchMode, cfg.MaxConcurrent)

			p := tea.NewProgram(statusModel)
			if _, err := p.Run(); err != nil {
				return fmt.Errorf("running status tui: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVarP(&watchMode, "watch", "w", false, "Watch for file changes and auto-refresh")

	return cmd
}

func modelsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "models",
		Short: "List and switch the AI model",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if cfg.APIKey == "" {
				return fmt.Errorf("run 'gt setup' first to set your API key")
			}

			fmt.Println("Fetching models...")
			client := ai.NewClient(cfg.APIKey, "")
			models, err := client.ListModels(context.Background())
			if err != nil {
				return err
			}

			selector := tui.NewModelSelect(models)
			p := tea.NewProgram(selector)
			finalModel, err := p.Run()
			if err != nil {
				return fmt.Errorf("running model selector: %w", err)
			}

			selected := finalModel.(tui.ModelSelectModel).Selected()
			if selected == "" {
				fmt.Println("No model selected.")
				return nil
			}

			cfg.Model = selected
			if err := config.Save(cfg); err != nil {
				return err
			}

			fmt.Printf("Model switched to: %s\n", selected)
			return nil
		},
	}
}
