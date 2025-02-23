package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
)

type Content struct {
	Folders []Folder
}

type Folder struct {
	Row

	Files []Row
}

type Row struct {
	URL string

	Name         string
	LastModified string
	Size         string
	Description  string
}

const (
	maxFetchRetries = 10

	lastModifiedLayout = "2006-01-02 15:04"
	nameLayout         = "2006-01/"

	baseURL = "https://arquivos.receitafederal.gov.br/dados/cnpj/dados_abertos_cnpj/"
)

var ()

func main() {
	now := time.Now()
	defer fmt.Println("Time elapsed:", time.Since(now))

	content := &Content{}

	folders, err := fetchFiles(baseURL, maxFetchRetries)
	if err != nil {
		panic(err)
	}

	content.Folders = make([]Folder, len(folders))
	for i, folder := range folders {
		files, err := fetchFiles(folder.URL, maxFetchRetries)
		if err != nil {
			panic(err)
		}

		content.Folders[i] = Folder{
			Row:   folder,
			Files: files,
		}
	}

	b, err := json.MarshalIndent(content, "", "  ")
	if err != nil {
		panic(err)
	}

	fmt.Println(string(b))
}

func shouldIgnoreRow(row *Row) bool {
	if row.Name == "Parent Directory" {
		return true
	}

	if row.Name == "temp/" {
		return true
	}

	return false
}

func fetchFiles(u string, retries int) ([]Row, error) {
	resp, err := http.Get(u)
	if err != nil {
		if retries <= 0 {
			return nil, err
		}

		retries--
		return fetchFiles(u, retries)
	}
	defer resp.Body.Close()

	doc, err := html.Parse(resp.Body)
	if err != nil {
		return nil, err
	}

	var rows []Row
	var f func(*html.Node)
	f = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "tr" {
			row := parseRow(n)
			if row != nil {
				if shouldIgnoreRow(row) {
					return
				}

				rowURL, err := url.JoinPath(u, row.Name)
				if err != nil {
					panic(err)
				}
				row.URL = rowURL

				rows = append(rows, *row)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			f(c)
		}
	}
	f(doc)

	return rows, nil
}

func parseRow(n *html.Node) *Row {
	var row Row
	var columns []string

	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "td" {
			text := extractText(c)
			columns = append(columns, text)
		}
	}

	if len(columns) < 5 {
		return nil
	}

	row.Name = columns[1]
	row.LastModified = columns[2]
	row.Size = columns[3]
	row.Description = columns[4]
	return &row
}

func extractText(n *html.Node) string {
	var text string
	var f func(*html.Node)
	f = func(n *html.Node) {
		if n.Type == html.TextNode {
			text += n.Data
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			f(c)
		}
	}
	f(n)
	return strings.TrimSpace(text)
}
