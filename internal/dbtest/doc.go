// Package dbtest holds the fixtures and helpers the database test packages
// share: connections to fresh databases, fixture tables, result readers and
// SQL assertions that more than one of database (its external tests),
// database/connectiontest, database/expressiontest, database/querytest,
// database/typetest and database/writetest use. A helper used by one test
// package stays in that package.
package dbtest
