// Package operator contains the generated Operator HTTP contract.
package operator

//go:generate npm ci --ignore-scripts --no-audit --no-fund
//go:generate ./node_modules/.bin/tsp compile .
//go:generate go tool oapi-codegen -config types.codegen.yaml openapi.yaml
//go:generate go tool oapi-codegen -config client.codegen.yaml openapi.yaml
//go:generate go tool oapi-codegen -config server.codegen.yaml openapi.yaml
//go:generate go tool oapi-codegen -config webapi/server.codegen.yaml openapi.yaml
