package paging_test

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/datasource/paging"
)

// The paging parameters of a hostile request (the ones the blog's
// TestMalformedRequestsNeverCauseServerErrors sends to /articles) are either
// read as a page the paginator can serve or refused with a 4xx error; none
// reaches the query as anything but a known field in a known direction,
// and none is a server error. The paginator reads request input, so it is
// the first place a crafted sort or page number arrives.
func TestPaginateMalformedParams(t *testing.T) {
	long := strings.Repeat("a", 5000)
	for name, params := range map[string]url.Values{
		"page=abc":            {"page": {"abc"}},
		"page=-1":             {"page": {"-1"}},
		"page=0":              {"page": {"0"}},
		"page huge":           {"page": {"99999999999999999999999"}},
		"page[]=1":            {"page[]": {"1"}},
		"two pages":           {"page": {"1", "2"}},
		"empty page":          {"page": {""}},
		"limit=-5":            {"limit": {"-5"}},
		"limit huge":          {"limit": {"100000000"}},
		"limit overflow":      {"limit": {"99999999999999999999999"}},
		"sort injection":      {"sort": {"title;DROP TABLE articles"}},
		"sort[]=title":        {"sort[]": {"title"}},
		"empty sort":          {"sort": {""}},
		"sort alias only":     {"sort": {"."}},
		"sort other alias":    {"sort": {"Users.password"}},
		"direction=sideways":  {"sort": {"title"}, "direction": {"sideways"}},
		"long direction":      {"sort": {"title"}, "direction": {long}},
		"direction only":      {"direction": {"desc"}},
		"long sort":           {"sort": {long}},
		"nul in sort":         {"sort": {"title\x00"}},
		"invalid utf-8 sort":  {"sort": {"\xff\xfe"}},
		"empty name":          {"": {""}},
		"several sorts":       {"sort": {"title", "body"}},
		"sort with direction": {"sort": {"title desc"}},
	} {
		q := &recordingQuery{repo: postsRepo, n: 3}
		_, err := paging.Paginate(context.Background(), q, params, paging.Settings{MaxLimit: 100})
		if err != nil {
			if status := cakehttp.ErrorStatus(err); status < 400 || status > 499 {
				t.Errorf("%s: error %v answers %d, want a 4xx", name, err, status)
			}
			continue
		}
		if q.limit < 1 || q.limit > 100 || q.offset < 0 {
			t.Errorf("%s: limit %d offset %d", name, q.limit, q.offset)
		}
		for _, o := range q.order {
			field := strings.TrimPrefix(o.Field, "PaginatorPosts.")
			if !postsRepo.HasField(field) || !slices.Contains([]string{"asc", "desc"}, o.Direction) {
				t.Errorf("%s: the query is ordered by %+v", name, o)
			}
		}
	}
}
