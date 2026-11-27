package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/anIcedAntFA/goshort/internal/cli"
	"github.com/spf13/cobra"
)

var updateCmd = &cobra.Command{
	Use:   "update <code>",
	Short: "Изменить срок, редирект или пароль ссылки",
	Args:  cobra.ExactArgs(1),
	RunE:  runUpdate,
}

func init() {
	updateCmd.Flags().String("expires", "", "новый срок жизни (7d, 30d; 0 — убрать)")
	updateCmd.Flags().Int("redirect-status", 0, "новый код редиректа: 301, 302, 307, 308")
	updateCmd.Flags().String("password", "", "новый пароль ссылки")
	updateCmd.Flags().Bool("remove-password", false, "убрать пароль")
	rootCmd.AddCommand(updateCmd)
}

func runUpdate(cmd *cobra.Command, args []string) error {
	code := args[0]
	expires, _ := cmd.Flags().GetString("expires")
	status, _ := cmd.Flags().GetInt("redirect-status")
	password, _ := cmd.Flags().GetString("password")
	removePassword, _ := cmd.Flags().GetBool("remove-password")

	if expires == "" && status == 0 && password == "" && !removePassword {
		return fmt.Errorf("укажите хотя бы одно изменение: --expires, --redirect-status, --password или --remove-password")
	}

	req := cli.UpdateRequest{ExpiresIn: expires, RedirectStatus: status}
	switch {
	case removePassword:
		empty := ""
		req.Password = &empty
	case password != "":
		req.Password = &password
	}

	client := cli.NewAPIClient(serverURL, apiKey)
	u, err := client.UpdateURL(cmd.Context(), code, req)
	if err != nil {
		return err
	}

	if jsonOut {
		return json.NewEncoder(os.Stdout).Encode(u)
	}

	fmt.Println("Ссылка обновлена")
	fmt.Println()
	fmt.Printf("  Ссылка:     %s\n", u.ShortURL)
	fmt.Printf("  Оригинал:   %s\n", u.OriginalURL)
	fmt.Printf("  Редирект:   %d\n", u.RedirectStatus)
	fmt.Printf("  Пароль:     %s\n", yesNo(u.PasswordProtected))
	if u.ExpiresAt != nil {
		fmt.Printf("  Истекает:   %s\n", cli.FormatTime(*u.ExpiresAt))
	} else {
		fmt.Printf("  Истекает:   бессрочно\n")
	}
	return nil
}
