package ormtest

import (
	"testing"
	"time"

	"github.com/gocake-dev/gocake/orm"
)

// MatchAuthor is an author with a home for the rows Matching reads.
type MatchAuthor struct {
	orm.Entity
	ID       int
	Name     string
	Articles []MatchArticle
	Comments []MatchComment
	Matching struct {
		Articles     *MatchArticle
		Tags         *JoinTag
		ArticlesTags *MatchArticleTag
	} `orm:"_matchingData"`
}

// MatchArticle is an article with a home for the rows Matching reads.
type MatchArticle struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Body      string
	Published string
	Tags      []JoinTag
	Comments  []MatchComment
	Author    *MatchAuthor
	Matching  struct {
		Comments     *MatchComment
		Tags         *JoinTag
		ArticlesTags *MatchArticleTag
	} `orm:"_matchingData"`
}

// MatchArticleTag is a row of the articles_tags junction table.
type MatchArticleTag struct {
	orm.Entity
	ArticleID int
	TagID     int
}

// MatchComment is a comment with its creation time.
type MatchComment struct {
	orm.Entity
	ID        int
	ArticleID int
	UserID    int
	Comment   string
	Created   time.Time
}

// MatchTables are the join fixtures read with the matching entities.
type MatchTables struct {
	JoinTables
	Authors      *orm.Table[MatchAuthor]
	Articles     *orm.Table[MatchArticle]
	Comments     *orm.Table[MatchComment]
	ArticlesTags *orm.Table[MatchArticleTag]
}

// SeedMatching makes the join fixtures and tables of the matching
// entities over them: authors hasMany Articles, articles belongsToMany
// Tags (through ArticlesTags when through is set).
func SeedMatching(t *testing.T, kind, dsn string, through bool) MatchTables {
	t.Helper()
	jt := SeedJoins(t, kind, dsn)
	m := MatchTables{
		JoinTables:   jt,
		Authors:      orm.NewTable[MatchAuthor](orm.TableConfig{Alias: "Authors", Connection: jt.Name}),
		Articles:     orm.NewTable[MatchArticle](orm.TableConfig{Alias: "Articles", Connection: jt.Name}),
		Comments:     orm.NewTable[MatchComment](orm.TableConfig{Alias: "Comments", Connection: jt.Name}),
		ArticlesTags: orm.NewTable[MatchArticleTag](orm.TableConfig{Alias: "ArticlesTags", Table: "articles_tags", Connection: jt.Name}),
	}
	orm.AddHasMany(m.Authors, "Articles", m.Articles, orm.HasManyConfig{})
	config := orm.BelongsToManyConfig{ForeignKey: "article_id", TargetForeignKey: "tag_id"}
	if through {
		config.Through = m.ArticlesTags
	}
	orm.AddBelongsToMany(m.Articles, "Tags", jt.Tags, config)
	return m
}
