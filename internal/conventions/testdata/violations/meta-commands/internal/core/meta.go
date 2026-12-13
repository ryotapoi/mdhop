package core

import resolver "fixture/internal/resolution"

type ConfiguredVault struct{}
type resolveMaps struct{}
type MetaViolation struct{}

func (ConfiguredVault) loadConfig() { _ = MetaViolation{} }

func MetaCheck() { ConfiguredVault{}.MetaCheck() }

func (v ConfiguredVault) MetaCheck() {
	v.loadConfig()
	anotherSchemaCheck()
}

func anotherSchemaCheck() { _ = schemaResult{} }

func MetaValidate() { ConfiguredVault{}.MetaValidate() }

func (ConfiguredVault) MetaValidate() {
	resolveAlias()
	_ = resolveMaps{}
	var MetaCheck bool
	_ = MetaCheck
}

var resolveAlias = resolver.Resolve

func Diagnose() { MetaValidate() }

type schemaResult = MetaViolation
