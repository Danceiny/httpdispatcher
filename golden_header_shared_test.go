package httpdispatcher

// Fake credentials carry the test-only- prefix, the escape hatch of the
// repository's secret scan; the auth scheme is joined to the value in code, so
// no quoted scheme-plus-credential literal sits in the source.
const (
	gwHdrTestOnlyBearer = "test-only-bearer-credential"
	gwHdrTestOnlyBasic  = "test-only-basic-credential"
)

var (
	gwHdrBearerValue = "Bearer " + gwHdrTestOnlyBearer
	gwHdrBasicValue  = "Basic " + gwHdrTestOnlyBasic
)
