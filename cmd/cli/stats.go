package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/anIcedAntFA/goshort/internal/cli"
	"github.com/spf13/cobra"
)

var statsCmd = &cobra.Command{
	Use:   "stats <code>",
	Short: "Показать данные короткой ссылки",
	Args:  cobra.ExactArgs(1),
	RunE:  runStats,
}

func init() {
	rootCmd.AddCommand(statsCmd)
}

func runStats(cmd *cobra.Command, args []string) error {
	code := args[0]
	client := cli.NewAPIClient(serverURL, apiKey)
	u, err := client.GetURL(cmd.Context(), code)
	if err != nil {
		return err
	}

	if jsonOut {
		return json.NewEncoder(os.Stdout).Encode(u)
	}

	custom := "нет"
	if u.IsCustom {
		custom = "да"
	}
	expires := "бессрочно"
	if u.ExpiresAt != nil {
		expires = cli.FormatTime(*u.ExpiresAt)
	}

	fmt.Printf("  Код:        %s\n", u.ShortCode)
	fmt.Printf("  Оригинал:   %s\n", u.OriginalURL)
	fmt.Printf("  Ссылка:     %s\n", u.ShortURL)
	fmt.Printf("  Свой адрес: %s\n", custom)
	fmt.Printf("  Редирект:   %d\n", u.RedirectStatus)
	fmt.Printf("  Пароль:     %s\n", yesNo(u.PasswordProtected))
	fmt.Printf("  Клики:      %d\n", u.ClickCount)
	fmt.Printf("  Создана:    %s\n", cli.FormatTime(u.CreatedAt))
	fmt.Printf("  Истекает:   %s\n", expires)
	return nil
}
