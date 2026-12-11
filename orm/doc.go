// Package orm maps database tables to Go structs, CakePHP's ORM. A Table
// reads rows of one table into entities: structs with typed fields, one
// per column. Queries take a context.Context and quote every identifier.
//
// Only Table.Find().All is ported so far; see specs/orm.md for what is
// missing.
package orm
