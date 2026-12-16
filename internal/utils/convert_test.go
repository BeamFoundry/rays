package utils_test

import (
	"reflect"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/internal/utils"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

type textLabelMap map[string]string

func (m *textLabelMap) UnmarshalText(text []byte) error {
	(*m)["raw"] = string(text)
	return nil
}

var _ = Describe("ConvertFromString", func() {
	type TextEnum struct {
		Enum[TextEnum]
		DEFAULT,
		TEXT Enum[TextEnum]
	}

	It("converts string to time.Duration", func() {
		v, err := ConvertFromString("15s", reflect.TypeFor[time.Duration]())
		Expect(err).NotTo(HaveOccurred())
		Expect(v.Interface()).To(Equal(15 * time.Second))

		_, err = ConvertFromString("not-a-duration", reflect.TypeFor[time.Duration]())
		Expect(err).To(HaveOccurred())
	})

	It("converts string to []byte", func() {
		v, err := ConvertFromString("hello", reflect.TypeFor[[]byte]())
		Expect(err).NotTo(HaveOccurred())
		Expect(v.Interface()).To(Equal([]byte("hello")))
	})

	It("converts string to TextUnmarshaler and pointer TextUnmarshaler", func() {
		expected := TextEnum{}.New().TEXT

		v, err := ConvertFromString("TEXT", reflect.TypeFor[TextEnum]())
		Expect(err).NotTo(HaveOccurred())
		Expect(v.Interface().(TextEnum).Enum).To(Equal(expected))

		vp, err := ConvertFromString("TEXT", reflect.TypeFor[*TextEnum]())
		Expect(err).NotTo(HaveOccurred())
		Expect(vp.Interface().(*TextEnum).Enum).To(Equal(expected))

		_, err = ConvertFromString("INVALID", reflect.TypeFor[TextEnum]())
		Expect(err).To(HaveOccurred())

		vm, err := ConvertFromString("eu-west", reflect.TypeFor[textLabelMap]())
		Expect(err).NotTo(HaveOccurred())
		Expect(vm.Interface().(textLabelMap)).To(Equal(textLabelMap{"raw": "eu-west"}))

		vmp, err := ConvertFromString("us-east", reflect.TypeFor[*textLabelMap]())
		Expect(err).NotTo(HaveOccurred())
		Expect(*vmp.Interface().(*textLabelMap)).To(Equal(textLabelMap{"raw": "us-east"}))
	})

	It("converts string to string, bool, signed/unsigned ints, and floats", func() {
		type Label string
		type Flag bool

		v, err := ConvertFromString("abc", reflect.TypeFor[Label]())
		Expect(err).NotTo(HaveOccurred())
		Expect(v.Interface()).To(Equal(Label("abc")))

		v, err = ConvertFromString("true", reflect.TypeFor[Flag]())
		Expect(err).NotTo(HaveOccurred())
		flagVal, ok := v.Interface().(Flag)
		Expect(ok).To(BeTrue())
		Expect(bool(flagVal)).To(BeTrue())

		v, err = ConvertFromString("-42", reflect.TypeFor[int32]())
		Expect(err).NotTo(HaveOccurred())
		Expect(v.Interface()).To(Equal(int32(-42)))

		v, err = ConvertFromString("42", reflect.TypeFor[uint16]())
		Expect(err).NotTo(HaveOccurred())
		Expect(v.Interface()).To(Equal(uint16(42)))

		v, err = ConvertFromString("3.5", reflect.TypeFor[float64]())
		Expect(err).NotTo(HaveOccurred())
		Expect(v.Interface()).To(Equal(float64(3.5)))
	})

	It("fails on invalid values or unsupported target types", func() {
		_, err := ConvertFromString("nope", reflect.TypeFor[bool]())
		Expect(err).To(HaveOccurred())

		_, err = ConvertFromString("nope", reflect.TypeFor[int]())
		Expect(err).To(HaveOccurred())

		_, err = ConvertFromString("nope", reflect.TypeFor[uint]())
		Expect(err).To(HaveOccurred())

		_, err = ConvertFromString("nope", reflect.TypeFor[float64]())
		Expect(err).To(HaveOccurred())

		_, err = ConvertFromString("nope", reflect.TypeFor[[]string]())
		Expect(err).To(HaveOccurred())
	})
})
