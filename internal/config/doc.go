// Package config loads and evaluates the roboteer Jsonnet config.
//
// The config file must evaluate to a function that takes the JWT claims as
// its "claims" parameter, and returns a list of permissions. Null entries are
// dropped, so conditional entries can be written as "if cond then entry"
// without an else branch. For example, with Harbor permissions:
//
//	function(claims) [
//	  { kind: 'project', namespace: 'acme-shared', access: { repository: ['pull'] } },
//	  if claims.repository == 'acme/scanner' then
//	    { kind: 'project', namespace: '*', access: { repository: ['pull'] } },
//	]
//
// This package doesn't know what a permission looks like. The backend parses
// them, see [github.com/RiskIdent/roboteer/v2/internal/backend.Backend].
// This package doesn't know what a permission looks like. The backend parses them.
// Imports are resolved relative to the importing file.
package config
