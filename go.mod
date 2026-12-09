module gorm.io/driver/kingbase

go 1.22

require (
	github.com/shopspring/decimal v1.4.0
	gorm.io/gorm v1.31.2
	kingbase.com/gokb v0.0.0
)

require (
	github.com/golang-sql/civil v0.0.0-20220223132316-b832511892a9 // indirect
	github.com/jinzhu/inflection v1.0.0 // indirect
	github.com/jinzhu/now v1.1.5 // indirect
	golang.org/x/text v0.20.0 // indirect
)

// Obtain the matching gokb SDK from Kingbase and configure a local replace
// in the main module. See docs/installation.md; the SDK is not distributed here.
