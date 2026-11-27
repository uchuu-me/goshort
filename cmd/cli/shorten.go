package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/anIcedAntFA/goshort/internal/cli"
	"github.com/spf13/cobra"
)

var shortenCmd = &cobra.Command{
	Use:   "shorten [url]",
	Short: "Создать короткую ссылку",
	Args:  cobra.MaximumNArgs(1),
	RunE:  runShorten,
}

func init() {
	shortenCmd.Flags().String("alias", "", "короткий адрес (например, my-link)")
	shortenCmd.Flags().String("expires", "", "срок жизни (например, 7d, 30d; 0 — бессрочно)")
	shortenCmd.Flags().Int("redirect-status", 0, "код редиректа: 301, 302, 307, 308 (по умолчанию 302)")
	shortenCmd.Flags().String("password", "", "пароль для доступа к ссылке")
	rootCmd.AddCommand(shortenCmd)
}

func runShorten(cmd *cobra.Command, args []string) error {
	var rawURL string
	if len(args) > 0 {
		rawURL = args[0]
	} else {
		scanner := bufio.NewScanner(os.Stdin)
		if scanner.Scan() {
			rawURL = strings.TrimSpace(scanner.Text())
		}
		if rawURL == "" {
			return fmt.Errorf("нужен URL: передайте аргументом или через stdin")
		}
	}

	alias, _ := cmd.Flags().GetString("alias")
	expires, _ := cmd.Flags().GetString("expires")
	redirectStatus, _ := cmd.Flags().GetInt("redirect-status")
	password, _ := cmd.Flags().GetString("password")

	client := cli.NewAPIClient(serverURL, apiKey)
	resp, err := client.CreateURL(cmd.Context(), cli.CreateRequest{
		URL:            rawURL,
		CustomAlias:    alias,
		ExpiresIn:      expires,
		RedirectStatus: redirectStatus,
		Password:       password,
	})
	if err != nil {
		return err
	}

	if jsonOut {
		return json.NewEncoder(os.Stdout).Encode(resp)
	}

	fmt.Println("Короткая ссылка создана")
	fmt.Println()
	fmt.Printf("  Ссылка:     %s\n", resp.ShortURL)
	fmt.Printf("  Оригинал:   %s\n", resp.OriginalURL)
	fmt.Printf("  Код:        %s\n", resp.ShortCode)
	fmt.Printf("  Редирект:   %d\n", resp.RedirectStatus)
	fmt.Printf("  Пароль:     %s\n", yesNo(resp.PasswordProtected))
	if resp.ExpiresAt != nil {
		fmt.Printf("  Истекает:   %s\n", *resp.ExpiresAt)
	} else {
		fmt.Printf("  Истекает:   бессрочно\n")
	}
	return nil
}

func yesNo(v bool) string {
	if v {
		return "да"
	}
	return "нет"
}
