package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"files-crawler/complementos"
)

func main() {
	var cfg complementos.Config
	flag.StringVar(&cfg.Source, "fonte", "", "ceis, cnep, pgfn_uniao, pgfn_fgts ou pncp")
	flag.StringVar(&cfg.Period, "competencia", "", "AAAA-MM-DD ou AAAA-QN para PGFN")
	flag.StringVar(&cfg.Output, "out", "", "destino JSONL")
	flag.StringVar(&cfg.Input, "input", "", "amostra local CSV, ZIP ou primeira página JSON do PNCP")
	flag.StringVar(&cfg.Batch, "lote", "", "subconjunto pgfn_uniao (sida ou prev)")
	flag.IntVar(&cfg.Pages, "paginas", 1, "máximo de páginas do PNCP, 0 para todas")
	flag.IntVar(&cfg.PageSize, "tamanho", 10, "registros por página do PNCP (10 a 500)")
	flag.Int64Var(&cfg.MaxMiB, "max-mib", 32, "limite por arquivo em MiB (PNCP até 8 por página)")
	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	meta, err := complementos.Collect(ctx, cfg)
	stop()
	if meta.Source != "" {
		json.NewEncoder(os.Stdout).Encode(meta)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
