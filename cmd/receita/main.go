package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"

	"files-crawler/receita"
)

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg := receita.DefaultConfig()
	flags := flag.NewFlagSet("receita", flag.ContinueOnError)
	flags.SetOutput(stderr)
	out := flags.String("out", "", "diretório de saída (obrigatório para coletar)")
	period := flags.String("competencia", "", "YYYY-MM (coleta a mais recente se omitida)")
	list := flags.Bool("listar", false, "listar competências ou o inventário da competência informada, sem baixar ZIPs")
	flags.StringVar(&cfg.Origin, "origem", cfg.Origin, "URL do compartilhamento público ou da raiz WebDAV")
	flags.IntVar(&cfg.Attempts, "tentativas", cfg.Attempts, "tentativas por requisição em falhas transitórias")
	flags.DurationVar(&cfg.Timeout, "timeout", cfg.Timeout, "tempo máximo por requisição")
	flags.Int64Var(&cfg.MaxFile, "max-arquivo", cfg.MaxFile, "bytes por ZIP")
	flags.Int64Var(&cfg.MaxTotal, "max-total", cfg.MaxTotal, "bytes de ZIPs por competência")
	flags.Int64Var(&cfg.MaxExpanded, "max-descompactado", cfg.MaxExpanded, "bytes descompactados por ZIP")
	flags.BoolVar(&cfg.Force, "forcar", false, "baixar de novo mesmo com cópia válida")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("argumentos inesperados, consulte -h")
	}
	client, err := receita.New(cfg)
	if err != nil {
		return err
	}
	var result any
	switch {
	case *list && *period == "":
		var periods []string
		periods, err = client.Periods(ctx)
		result = map[string]any{"origem": cfg.Origin, "competencias": periods}
	case *list:
		result, err = client.List(ctx, *period)
	default:
		result, err = client.Collect(ctx, *out, *period)
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil && err != flag.ErrHelp {
		fmt.Fprintln(os.Stderr, "alerta:", err)
		os.Exit(1)
	}
}
