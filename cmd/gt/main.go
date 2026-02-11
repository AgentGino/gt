package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"

	"github.com/himakarreddy/gt/internal/ai"
	"github.com/himakarreddy/gt/internal/config"
	gitpkg "github.com/himakarreddy/gt/internal/git"
	"github.com/himakarreddy/gt/internal/tui"
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "gt",
		Short: "AI-powered git commit tool",
		Long:  "gt uses AI via OpenRouter to generate per-file commit messages with a TUI interface.",
	}

	rootCmd.AddCommand(setupCmd(), initCmd(), statusCmd(), modelsCmd())

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

// ── gt setup ────────────────────────────────────────────────────────────
// Configure OpenRouter API key and select a model.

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

// ── gt init ─────────────────────────────────────────────────────────────
// Initialize git repo + create GitHub repo + add remote.

func initCmd() *cobra.Command {
	var repoName string
	var public bool

	cmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize git repo and create a GitHub remote",
		Long: `Initialize a git repository in the current directory and optionally
create a private GitHub repository using the gh CLI.

Examples:
  gt init -r my-project          # create private repo "my-project"
  gt init -r org/my-project      # create under an org
  gt init -r my-project --public # create public repo
  gt init                        # just init git, no remote`,
		RunE: func(cmd *cobra.Command, args []string) error {
			// 1. git init
			if gitpkg.IsRepo() {
				fmt.Println("  git repo already initialized")
			} else {
				if err := gitpkg.InitRepo(); err != nil {
					return err
				}
				fmt.Println("  initialized git repository")
			}

			// if no repo name, we're done
			if repoName == "" {
				fmt.Println("\n  tip: use -r <name> to create a GitHub repo")
				return nil
			}

			// 2. check gh CLI
			if !gitpkg.HasGhCLI() {
				return fmt.Errorf("GitHub CLI (gh) is not installed or not authenticated\n  install: https://cli.github.com\n  then run: gh auth login")
			}

			// 3. create GitHub repo
			visibility := "private"
			if public {
				visibility = "public"
			}
			fmt.Printf("  creating %s GitHub repo: %s\n", visibility, repoName)

			repoURL, err := gitpkg.CreateGhRepo(repoName, !public)
			if err != nil {
				return err
			}

			// normalize URL — make sure we have an SSH URL for the remote
			if repoURL == "" {
				// shouldn't happen but safety
				if filepath.Base(repoName) == repoName {
					repoURL = fmt.Sprintf("git@github.com:%s/%s.git", getGhUser(), repoName)
				} else {
					repoURL = fmt.Sprintf("git@github.com:%s.git", repoName)
				}
			}

			// 4. add/update origin remote
			if gitpkg.HasRemote("origin") {
				if err := gitpkg.SetRemoteURL("origin", repoURL); err != nil {
					return err
				}
				fmt.Printf("  updated origin → %s\n", repoURL)
			} else {
				if err := gitpkg.AddRemote("origin", repoURL); err != nil {
					return err
				}
				fmt.Printf("  added origin → %s\n", repoURL)
			}

			fmt.Println("\n  ready! use 'gt setup' to configure AI, then 'gt status' to start committing")
			return nil
		},
	}

	cmd.Flags().StringVarP(&repoName, "repo", "r", "", "GitHub repo name (e.g. my-project or org/my-project)")
	cmd.Flags().BoolVar(&public, "public", false, "Create a public repo (default: private)")

	return cmd
}

func getGhUser() string {
	out, err := gitpkg.GhUser()
	if err != nil {
		return "unknown"
	}
	return out
}

// ── gt status ───────────────────────────────────────────────────────────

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
			statusModel := tui.NewStatusModel(changes, client, cfg.Model, watchMode)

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

// ── gt models ───────────────────────────────────────────────────────────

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
