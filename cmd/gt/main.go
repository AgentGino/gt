package main

import (
	"context"
	"fmt"
	"os"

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

	rootCmd.AddCommand(initCmd(), statusCmd(), modelsCmd())

	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

func initCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Configure API key and select a model",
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

			fmt.Printf("Config saved to %s\n", config.Path())
			fmt.Printf("Model: %s\n", selected)
			return nil
		},
	}
}

func statusCmd() *cobra.Command {
	var watchMode bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show changed files with AI-generated commit messages",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !gitpkg.IsRepo() {
				return fmt.Errorf("not a git repository")
			}

			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if cfg.APIKey == "" || cfg.Model == "" {
				return fmt.Errorf("run 'gt init' first to configure API key and model")
			}

			changes, err := gitpkg.Status()
			if err != nil {
				return err
			}
			if len(changes) == 0 && !watchMode {
				fmt.Println("Nothing to commit, working tree clean.")
				return nil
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
				return fmt.Errorf("run 'gt init' first to set your API key")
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
