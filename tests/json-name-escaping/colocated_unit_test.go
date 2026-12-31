package json_name_escaping_test

import "testing"

// The colocated pdfcore tests: the name rule, scalarRaw, tree IDs and their
// lookup, structure and font fields, the diff, the encryption /CF lookup,
// name fields and messages the fixture does not reach, pdfcpu decode and
// render error text, and content-stream name tokens.
func TestPdfcoreNameUnitTests(t *testing.T) {
	runColocated(t, "./internal/pdfcore/",
		"TestNameText",
		"TestNameText_OutputDecodesToInput",
		"TestNameText_OutputIsValidUTF8",
		"TestNameText_InvalidInputPrintsAsPrintableASCII",
		"TestNameText_NoTwoInputsCollide",
		"TestInvalidBytesText",
		"TestCanonicalName",
		"TestCanonicalName_Properties",
		"TestInvalidBytesText_Properties",
		"TestInvalidBytesError",
		"TestLookupNameKey",
		"TestLookupNameKey_PrintedFormFindsEveryKey",
		"TestLookupNameKey_EscapedSegmentDecodes",
		"TestNodeIDKey_ReversesExactly",
		"FuzzNameText",
		"TestScalarRaw_NameRendering",
		"TestNameEscaping_TreeIDsAndRawKeys",
		"TestNameEscaping_EscapedIDsResolve",
		"TestNameEscaping_DupKeysGetTheirOwnIDs",
		"TestNameEscaping_HashKeysGetDistinctIDs",
		"TestNameEscaping_EveryTreeIDResolvesAfterJSON",
		"TestNameEscaping_ObjectDetailKeys",
		"TestNameEscaping_Structure",
		"TestNameEscaping_FontNames",
		"TestNameEscaping_HandBuiltHashDictIDs",
		"TestNameEscaping_RawByteSegmentStillResolves",
		"TestNameEscaping_DiffComparesRawAndDisplaysEscaped",
		"TestNameEscaping_DiffCompareKeepsNameTokenBoundaries",
		"TestNameEscaping_EncryptionCryptFilterReadThroughRawName",
		"TestNameEscaping_SignatureSubFilter",
		"TestNameEscaping_PageResourceNamesOutsideTheFixture",
		"TestNameEscaping_RoleMapMessages",
		"TestNameEscaping_NonImageSubtypeContainerPrintsNamesEscaped",
		"TestNameEscaping_StreamFilterNameInDetailAndDecodeError",
		"TestNameEscaping_EmbeddedUnmeasuredFilterNameEscaped",
		"TestNameEscaping_StructureFaultMessages",
		"TestNameEscaping_PropertyListMessages",
		"TestNameEscaping_ImageIndexEntryWarnings",
		"TestNameEscaping_ReverseRefParentType",
		"TestNameEscaping_ValidateFormUnreadMessage",
		"TestNameEscaping_ImageFilterAndRenderError",
		"TestNameEscaping_DiffFallbackShowsKeyAndNameBoundaries",
		"TestNameEscaping_NonImageSubtypeKeepsRefsAndEscapesStrings",
		"TestNameEscaping_MarkedContentTagDecoded",
		"TestNameEscaping_ColonKeyNodeIDsOpen",
		"TestNameEscaping_NameTokenInMessages",
		"TestNameEscaping_PropertyListLookupTakesDecodedName",
		"TestNameEscaping_ContentStreamNameTokens",
		"TestNameEscaping_ContentStreamRawKeepsBytes",
		"TestNameEscaping_StructureOfRawByteNameTokens",
		"TestValidateUA_NameTokenInMessageIsEscapedNotQuoted",
		"TestTokenizeContentStream_InvalidNameBytesAsHashHex",
		"TestTokenizeContentStream_ValidNamesKeepTheirSpelling",
		"TestTokenizeContentStream_OtherTokensKeepInvalidBytes",
		"TestTokenizeContentStream_PositionsCountSourceBytes",
		"TestTokenizeContentStream_NameTokenDecodesLikeItsSource",
	)
}

// The colocated CLI tests: --xobject, --ops and classifyDo, and plain text.
func TestCLINameUnitTests(t *testing.T) {
	runColocated(t, "./cmd/cli/",
		"TestNameEscaping_XObjectFlagTakesPrintedForm",
		"TestNameEscaping_OpsClassifiesEscapedDo",
		"TestNameEscaping_ClassifyDoDecodesOperand",
		"TestNameEscaping_PlainStructure",
		"TestNameEscaping_PlainTree",
		"TestNameEscaping_PlainObject",
		"TestNameEscaping_OpsParamsOfRawByteNames",
		"TestNameEscaping_OpsClassifiesRawByteDo",
		"TestNameEscaping_ClassifiesDoThatDoesNotDecode",
		"TestNameEscaping_XObjectFlagTakesPrintedDoOperand",
		"TestNameEscaping_PlainStreamOfRawByteNames",
		"TestNameEscaping_RawStreamKeepsNameBytes",
	)
}

// The colocated GUI service tests: node IDs after the JSON round trip.
func TestGUIServiceNameUnitTests(t *testing.T) {
	runColocated(t, "./internal/pdfservice/",
		"TestNameIDs_SurviveTheJSONRoundTrip",
		"TestNameIDs_ColonKeyOpensAfterTheJSONRoundTrip",
	)
}
