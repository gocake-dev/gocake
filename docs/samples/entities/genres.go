package entities

import "github.com/gocake-dev/gocake/orm"

// Genre is a style of music; the programme links performers to it by its
// short code ("folk"), not by its id.
type Genre struct {
	orm.Entity
	ID         int
	Code       string
	Name       string
	Performers []Performer
}

// NewGenresTable builds the genres table. The junction performer_genres
// holds a genre's code in genre_code, so BindingKey names the column of
// genres that ForeignKey refers to.
func NewGenresTable(connection string) (*orm.Table[Genre], *orm.BelongsToMany[Genre, Performer]) {
	genres := orm.NewTable[Genre](orm.TableConfig{Alias: "Genres", Connection: connection})
	performers := orm.NewTable[Performer](orm.TableConfig{Alias: "Performers", Connection: connection})
	byCode := orm.AddBelongsToMany(genres, "Performers", performers, orm.BelongsToManyConfig{
		JoinTable: "performer_genres", ForeignKey: "genre_code", BindingKey: "code",
	})
	return genres, byCode
}
