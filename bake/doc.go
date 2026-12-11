// Package bake generates gocake code from a database schema, the port of
// CakePHP's Bake plugin. `cake bake model <Name>` reads a table's columns,
// indexes and foreign keys and writes its table and entity files: the
// associations it can tell from the names and constraints, validation from
// the column types, application rules and behaviors. `cake bake controller
// <Name>` writes a controller with the index, view, add, edit and delete
// actions for a baked model. `cake bake command|middleware|component|helper|behavior
// <Name>` writes the skeleton of a class of that kind (ClassCommand).
//
// An application adds the commands it wants to its console:
//
//	commands.Add("bake model", bake.NewModelCommand()).
//		Add("bake controller", bake.NewControllerCommand())
//
// Generated code is formatted with go/format before it is written.
package bake
