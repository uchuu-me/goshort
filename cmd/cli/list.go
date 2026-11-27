package main

import (
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/anIcedAntFA/goshort/internal/cli"
	"github.com/spf13/cobra"
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "Список коротких ссылок (постранично)",
	Args:  cobra.NoArgs,
	RunE:  runList,
}

func init() {
	listCmd.Flags().Int("page", 1, "номер страницы")
	listCmd.Flags().Int("per-page", 20, "элементов на странице")
	rootCmd.AddCommand(listCmd)
}

func runList(cmd *cobra.Command, _ []string) error {
	page, _ := cmd.Flags().GetInt("page")
	perPage, _ := cmd.Flags().GetInt("per-page")

	client := cli.NewAPIClient(serverURL, apiKey)
	resp, err := client.ListURLs(cmd.Context(), page, perPage)
	if err != nil {
		return err
	}

	if jsonOut {
		return json.NewEncoder(os.Stdout).Encode(resp)
	}

	if len(resp.Data) == 0 {
		fmt.Printf("Ссылок нет (страница %d)\n", page)
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "КОД\tИСХОДНЫЙ URL\tРЕДИРЕКТ\tПАРОЛЬ\tКЛИКИ\tСОЗДАНА\tИСТЕКАЕТ")

	for _, u := range resp.Data {
		created := cli.FormatTime(u.CreatedAt)
		expires := "бессрочно"
		if u.ExpiresAt != nil {
			expires = cli.FormatTime(*u.ExpiresAt)
		}
		originalURL := u.OriginalURL
		if len(originalURL) > 50 {
			originalURL = originalURL[:47] + "..."
		}
		fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%d\t%s\t%s\n",
			u.ShortCode, originalURL, u.RedirectStatus, yesNo(u.PasswordProtected),
			u.ClickCount, created, expires)
	}

	_ = w.Flush()

	p := resp.Pagination
	fmt.Printf("\nСтраница %d из %d (всего %d)\n", p.Page, p.TotalPages, p.Total)
	return nil
}
