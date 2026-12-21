package scaffold

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

// DefaultExportCSVMaxRows is the default row cap applied when
// Scaffold.ExportCSV is true and ExportCSVMaxRows is zero.
const DefaultExportCSVMaxRows = 10000

const csvStreamBatchSize = 500

// wantsCSV reports whether req asks for a CSV export via ?format=csv,
// route extension .csv, or Accept: text/csv.
func (s *Scaffold[E]) wantsCSV(req *cakehttp.ServerRequest) bool {
	if !s.ExportCSV || req == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(req.Query().Get("format")), "csv") {
		return true
	}
	if p, ok := routing.RequestParams(req); ok && strings.EqualFold(p.Ext, "csv") {
		return true
	}
	if ext, ok := req.Param("_ext").(string); ok && strings.EqualFold(ext, "csv") {
		return true
	}
	return cakehttp.PreferredType(req, "text/csv", "text/html", "application/json") == "text/csv"
}

// exportCSV streams RFC 4180 CSV via cakehttp.StreamResponse using bounded
// chunks (keeping memory O(batchSize)), deterministically ordered via
// paging.ResolveOrder, formatting each row with IndexFields + FieldFormatters,
// expanding active CustomFields into individual labeled CSV columns, and
// neutralizing CSV formula injection unless ExportCSVAllowFormulas is true.
func (s *Scaffold[E]) exportCSV(ctx context.Context, r *request, q *orm.Query[E]) error {
	settings := r.sortableSettings(s.Paginate, s.table.Alias())
	order := paging.ResolveOrder(s.table, r.c.Request().Query(), settings)
	for _, o := range order {
		if strings.EqualFold(o.Direction, paging.Desc) {
			q.OrderByDesc(o.Field)
		} else {
			q.OrderByAsc(o.Field)
		}
	}

	maxRows := s.ExportCSVMaxRows
	if maxRows <= 0 {
		maxRows = DefaultExportCSVMaxRows
	}

	// Prefetch the first batch before returning a 200 streaming response so
	// database/query errors surface cleanly as HTTP errors instead of mid-stream.
	firstLimit := min(csvStreamBatchSize, maxRows)
	firstBatch, err := q.Clone().Limit(firstLimit).Offset(0).All(ctx)
	if err != nil {
		return err
	}

	headers := s.csvHeaders(r)

	plural := utility.Underscore(r.c.Name())
	if plural == "" {
		plural = s.table.TableName()
	}
	filename := sanitizeCSVFilename(plural) + ".csv"

	streamResp, err := cakehttp.NewStreamResponse(
		"CSVStreamResponse",
		func(cakehttp.StreamOptions) string { return "text/csv" },
		func(sr *cakehttp.StreamResponse, w io.Writer) error {
			cw := csv.NewWriter(w)
			cw.UseCRLF = true // RFC 4180 CRLF line endings

			if err := cw.Write(headers); err != nil {
				return err
			}

			writeBatch := func(batch []E) error {
				for i := range batch {
					rec, recErr := s.recordForExport(r, &batch[i])
					if recErr != nil {
						return recErr
					}
					if len(r.customDefs) > 0 {
						expandCustomFieldsOnView(&rec, r.customCol, r.customDefs, &batch[i])
					}
					row := make([]string, len(rec.Fields))
					for j, f := range rec.Fields {
						val := f.Value
						if !s.ExportCSVAllowFormulas {
							val = neutralizeCSVFormula(val)
						}
						row[j] = val
					}
					if wErr := cw.Write(row); wErr != nil {
						return wErr
					}
				}
				cw.Flush()
				if fErr := cw.Error(); fErr != nil {
					return fErr
				}
				sr.Flush(w)
				return nil
			}

			if err := writeBatch(firstBatch); err != nil {
				return err
			}

			written := len(firstBatch)
			for written < maxRows && len(firstBatch) == firstLimit {
				nextLimit := min(csvStreamBatchSize, maxRows-written)
				batch, qErr := q.Clone().Limit(nextLimit).Offset(written).All(ctx)
				if qErr != nil {
					return qErr
				}
				if len(batch) == 0 {
					break
				}
				if err := writeBatch(batch); err != nil {
					return err
				}
				written += len(batch)
				if len(batch) < nextLimit {
					break
				}
			}
			return nil
		},
		cakehttp.StreamOptions{FlushEvery: csvStreamBatchSize, HasFlushEvery: true},
	)
	if err != nil {
		return err
	}

	resp := streamResp.Response
	resp.SetStatus(http.StatusOK)
	resp.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	r.c.SetResponse(resp)
	r.c.DisableAutoRender()
	return nil
}

func (s *Scaffold[E]) csvHeaders(r *request) []string {
	var headers []string
	replacedCustom := false
	for _, col := range r.fields {
		if len(r.customDefs) > 0 && col.Name == r.customCol {
			for _, def := range r.customDefs {
				headers = append(headers, def.DisplayLabel())
			}
			replacedCustom = true
			continue
		}
		label := utility.Humanize(col.Name, "_")
		for _, a := range r.readAssocs {
			if a.Type() == orm.ManyToOne && a.info.ForeignKey == col.Name {
				label = utility.Humanize(utility.Underscore(a.Property()), "_")
				break
			}
		}
		headers = append(headers, label)
	}
	if len(r.customDefs) > 0 && !replacedCustom {
		for _, def := range r.customDefs {
			headers = append(headers, def.DisplayLabel())
		}
	}
	return headers
}

// csvExportURL builds the current index URL with format=csv while preserving
// active query parameters (such as filter and sort parameters).
func csvExportURL(baseURL string, query url.Values) string {
	if baseURL == "" {
		return ""
	}
	u, err := url.Parse(baseURL)
	if err != nil {
		return baseURL
	}
	q := u.Query()
	for k, vals := range query {
		if k == "page" || k == "limit" {
			continue
		}
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	q.Set("format", "csv")
	u.RawQuery = q.Encode()
	return u.String()
}

// neutralizeCSVFormula prefixes cell values starting with spreadsheet formula
// triggers ('=', '+', '-', '@', '\t', '\r') with a single quote to mitigate
// CSV formula injection.
func neutralizeCSVFormula(val string) string {
	if val == "" {
		return val
	}
	switch val[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + val
	default:
		return val
	}
}

func sanitizeCSVFilename(name string) string {
	var b strings.Builder
	for i := range len(name) {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return "export"
	}
	return b.String()
}
