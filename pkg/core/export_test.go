package core

// FallbackEnglishValidatorForTest exposes getFallbackEnglishValidator for package core_test.
func FallbackEnglishValidatorForTest() TagStructValidator {
	return getFallbackEnglishValidator()
}
