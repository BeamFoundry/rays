package config_test

import (
	"reflect"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	. "github.com/BeamFoundry/rays/internal/boot/config"
	. "github.com/BeamFoundry/rays/pkg/lang"
)

var _ = Describe("Convert", func() {
	var c *Config

	BeforeEach(func() {
		c = NewConfig()
	})

	Context("Source is same as Destination", func() {
		It("can convert string to string", func() {
			v, err := Convert(c, "42", reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
		})
		It("can convert nil to pointer type", func() {
			v, err := Convert(c, nil, reflect.TypeFor[*string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.IsNil()).To(BeTrue())
		})
	})

	Context("Source is a string", func() {
		type TextEnum struct {
			Enum[TextEnum]
			DEFAULT,
			TEXT Enum[TextEnum]
		}
		It("can convert string to time.Duration", func() {
			t := time.Minute * 30
			v, err := Convert(c, "30m", reflect.TypeFor[time.Duration]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(t))).To(BeTrue())
		})
		It("can use a string with a TextUnmarshaler (Enum)", func() {
			e := TextEnum{}.New().TEXT
			v, err := Convert(c, "TEXT", reflect.TypeFor[TextEnum]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.FieldByName("Enum").Equal(reflect.ValueOf(e))).To(BeTrue())
			t, ok := v.Interface().(TextEnum)
			Expect(ok).To(BeTrue())
			Expect(t.Enum).To(Equal(e))
		})
		It("can use a string with a *TextUnmarshaler (Enum)", func() {
			e := TextEnum{}.New().TEXT
			v, err := Convert(c, "TEXT", reflect.TypeFor[*TextEnum]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Elem().FieldByName("Enum").Equal(reflect.ValueOf(e))).To(BeTrue())
			t, ok := v.Elem().Interface().(TextEnum)
			Expect(ok).To(BeTrue())
			Expect(t.Enum).To(Equal(e))
		})
		It("will fail to convert a bad string to Enum", func() {
			_, err := Convert(c, "BAD", reflect.TypeFor[TextEnum]())
			Expect(err).To(HaveOccurred())
		})
		It("can convert a string to []byte", func() {
			_, err := Convert(c, "text", reflect.TypeFor[[]byte]())
			Expect(err).NotTo(HaveOccurred())
		})
		It("can convert string to bool", func() {
			v, err := Convert(c, "true", reflect.TypeFor[bool]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(true))).To(BeTrue())
			_, err = Convert(c, "Toto", reflect.TypeFor[bool]())
			Expect(err).To(HaveOccurred())
		})
		It("can convert string to int", func() {
			v, err := Convert(c, "42", reflect.TypeFor[int]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(int(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[int8]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(int8(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[int16]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(int16(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[int32]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(int32(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[int64]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(int64(42)))).To(BeTrue())
		})
		It("can convert string to uint", func() {
			v, err := Convert(c, "42", reflect.TypeFor[uint]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(uint(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[uint8]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(uint8(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[uint16]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(uint16(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[uint32]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(uint32(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[uint64]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(uint64(42)))).To(BeTrue())
		})
		It("can convert string to a float", func() {
			v, err := Convert(c, "42", reflect.TypeFor[float32]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(float32(42)))).To(BeTrue())
			v, err = Convert(c, "42", reflect.TypeFor[float64]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(float64(42)))).To(BeTrue())
		})
		It("will fail to convert invalid numeric strings", func() {
			_, err := Convert(c, "true", reflect.TypeFor[int]())
			Expect(err).To(HaveOccurred())
			_, err = Convert(c, "true", reflect.TypeFor[uint]())
			Expect(err).To(HaveOccurred())
			_, err = Convert(c, "true", reflect.TypeFor[float32]())
			Expect(err).To(HaveOccurred())
		})
		It("rejects out-of-range numeric strings at destination width", func() {
			_, err := Convert(c, "65536", reflect.TypeFor[uint16]())
			Expect(err).To(HaveOccurred())
			v, err := Convert(c, "65535", reflect.TypeFor[uint16]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(uint16(65535)))).To(BeTrue())

			_, err = Convert(c, "128", reflect.TypeFor[int8]())
			Expect(err).To(HaveOccurred())
			v, err = Convert(c, "127", reflect.TypeFor[int8]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(int8(127)))).To(BeTrue())

			_, err = Convert(c, "1e39", reflect.TypeFor[float32]())
			Expect(err).To(HaveOccurred())
			v, err = Convert(c, "3.5", reflect.TypeFor[float32]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(float32(3.5)))).To(BeTrue())
		})
		It("converts string to defined bool and defined string types", func() {
			type Enabled bool
			type Label string

			v, err := Convert(c, "true", reflect.TypeFor[Enabled]())
			Expect(err).NotTo(HaveOccurred())
			enabled, ok := v.Interface().(Enabled)
			Expect(ok).To(BeTrue())
			Expect(bool(enabled)).To(BeTrue())

			_, err = Convert(c, "invalid", reflect.TypeFor[Enabled]())
			Expect(err).To(HaveOccurred())

			v, err = Convert(c, "hello", reflect.TypeFor[Label]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Interface()).To(Equal(Label("hello")))
		})
		It("preserves text of defined string source types", func() {
			type Raw string

			v, err := Convert(c, Raw("42"), reflect.TypeFor[int]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf(int(42)))).To(BeTrue())

			v, err = Convert(c, Raw("hello"), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("hello"))).To(BeTrue())
		})
		It("can not convert a string to []string", func() {
			_, err := Convert(c, "text", reflect.TypeFor[[]string]())
			Expect(err).To(HaveOccurred())
		})
	})

	Context("Destination is a string", func() {
		It("can convert a bool to string", func() {
			v, err := Convert(c, true, reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("true"))).To(BeTrue())
		})
		It("can convert an int to string", func() {
			v, err := Convert(c, int(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, int8(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, int16(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, int32(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, int64(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
		})
		It("can convert a uint to string", func() {
			v, err := Convert(c, uint(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, uint8(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, uint16(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, uint32(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, uint64(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
		})
		It("can convert a float to string", func() {
			v, err := Convert(c, float32(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
			v, err = Convert(c, float64(42), reflect.TypeFor[string]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Equal(reflect.ValueOf("42"))).To(BeTrue())
		})
		It("will fail to convert unsupported types to string", func() {
			_, err := Convert(c, []int{1}, reflect.TypeFor[string]())
			Expect(err).To(HaveOccurred())
		})
		It("converts formatted values to defined string types", func() {
			type Label string

			v, err := Convert(c, 42, reflect.TypeFor[Label]())
			Expect(err).NotTo(HaveOccurred())
			Expect(v.Interface()).To(Equal(Label("42")))
		})
	})

	Context("Source and Destination is not a string", func() {
		It("can not convert", func() {
			_, err := Convert(c, int(42), reflect.TypeFor[uint]())
			Expect(err).To(HaveOccurred())
		})
	})
})
