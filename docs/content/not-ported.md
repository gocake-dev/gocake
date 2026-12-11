---
title: "What is not ported"
linkTitle: "Not ported"
group: "Getting Started"
weight: 60
description: "What gocake leaves out of CakePHP, what it does differently, and what is still to come."
---

gocake ports CakePHP 5 package by package, and checks each package against
CakePHP's own test suite: every test case there is either ported to a Go test
or declared not to apply, with a reason. This page lists what is left out on
purpose, what is still being built, and every declared case.

## Left out by design

One CakePHP package has no counterpart in gocake:

| CakePHP | Why |
|---|---|
| Lock | Not part of gocake's scope. |

CakePHP's service container is `core.Container`; most Go applications
still wire their dependencies in code, a controller being a struct whose
fields hold the tables and services it uses.

## Porting status

All 26 CakePHP 5 framework and plugin packages in scope are ported and verified
against CakePHP's reference test suite (`0` unaccounted cases across all 26
packages). The table below is generated directly from `docs/assets/deviations/*.tsv`.

## Declared differences

A test case below exercises something that cannot happen in Go (a PHP
configuration setting, a class looked up by name) or something gocake
decided to do differently. Where gocake does it differently, the reason says
how.

{{< deviations >}}
