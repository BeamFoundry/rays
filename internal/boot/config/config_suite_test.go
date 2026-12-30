package config_test

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/boot/config"
	"github.com/BeamFoundry/rays/internal/boot/logger"
	"github.com/BeamFoundry/rays/pkg/core"
	"github.com/BeamFoundry/rays/pkg/i18n"
	_ "github.com/BeamFoundry/rays/pkg/testing"
	. "github.com/BeamFoundry/rays/pkg/util"
	"github.com/go-playground/locales/fr"
	"github.com/go-playground/validator/v10"
	frtranslations "github.com/go-playground/validator/v10/translations/fr"
)

type strictStringCode string

func (s *strictStringCode) UnmarshalText(text []byte) error {
	val := string(text)
	if val != "42" && val != "ok" {
		return errors.New("invalid strict string code")
	}
	*s = strictStringCode(val)
	return nil
}

type failingMessageValidator struct {
	err error
}

func (f failingMessageValidator) Validate(_ any) error {
	return f.err
}

func (f failingMessageValidator) TranslateValidationErrors(_ validator.ValidationErrors, _ ...string) validator.ValidationErrorsTranslations {
	return validator.ValidationErrorsTranslations{}
}

type failingFS struct{}

func (failingFS) Open(_ string) (fs.File, error) {
	return nil, errors.New("failing filesystem error")
}

type unreadableFileFS struct {
	fs.FS
}

func (u unreadableFileFS) Open(name string) (fs.File, error) {
	f, err := u.FS.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", name, err)
	}
	stat, err := f.Stat()
	if err != nil {
		if closeErr := f.Close(); closeErr != nil {
			return nil, errors.Join(err, closeErr)
		}
		return nil, fmt.Errorf("stat %s: %w", name, err)
	}
	if stat.IsDir() {
		return f, nil
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close %s: %w", name, err)
	}
	return nil, errors.New("cannot read file")
}

func TestConfig(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Internal/Config Suite")
}

/*
var _ = AfterEach(func() {
	config.NewConfig().ResetDefaults()
})
*/

type Book struct {
	title    *string
	author   string
	pages    int `validate:"gt=0"`
	released bool
}

type BookElemsString struct {
	books []string
}

type BookElem struct {
	book Book
}

type BookElemsSlice struct {
	books []Book `validate:"dive"`
}

type BookElemsMapObject struct {
	books map[string]Book
}

type BookElemsMapObjectPointer struct {
	books map[string]*Book
}

type BookElemsMapStringPointer struct {
	books map[string]*string
}

type BookElemsMap struct {
	books []map[string]string
}

type BookElemsMapEntry struct {
	books []MapEntry[string, string]
}

type BookElemsMapEntryPointer struct {
	books []MapEntry[string, *Book]
}

type BookElemPointer struct {
	book *Book
}

type TranslationMap struct {
	en map[string]string
	fr map[string]string
}

type FailingTextUnmarshaler struct {
	val string
}

func (f *FailingTextUnmarshaler) UnmarshalText(text []byte) error {
	if string(text) == "invalid" {
		return errors.New("cannot unmarshal text")
	}
	f.val = string(text)
	return nil
}

type TextMap map[string]string

func (m *TextMap) UnmarshalText(text []byte) error {
	k, v, ok := strings.Cut(string(text), "=")
	if !ok {
		return errors.New("invalid key=value pair")
	}
	*m = TextMap{k: v}
	return nil
}

type ValueTextMap map[string]string

func (m ValueTextMap) UnmarshalText(text []byte) error {
	k, v, ok := strings.Cut(string(text), "=")
	if !ok {
		return errors.New("invalid key=value pair")
	}
	m[k] = v
	return nil
}

type InPlacePointerTextMap map[string]string

func (m *InPlacePointerTextMap) UnmarshalText(text []byte) error {
	k, v, ok := strings.Cut(string(text), "=")
	if !ok {
		return errors.New("invalid key=value pair")
	}
	(*m)[k] = v
	return nil
}

//go:embed testdata/*
var testdata embed.FS

var _ = Describe("config", func() {
	lesmis := map[string]any{
		"title":    "Les Miserables",
		"author":   "Victor Hugo",
		"pages":    2783,
		"released": true,
	}

	germinal := map[string]any{
		"title":    "Germinal",
		"author":   "Emile Zola",
		"pages":    562,
		"released": true,
	}

	favoritesTitles := map[string]any{
		"favorites": map[string]any{
			"books": []any{
				"Les Miserables",
				"Germinal",
			},
		},
	}

	favorite := map[string]any{
		"favorite": map[string]any{
			"book": lesmis,
		},
	}

	favorites := map[string]any{
		"favorites": map[string]any{
			"books": map[string]any{
				"Les Miserables": lesmis,
				"Germinal":       germinal,
			},
		},
	}

	favoritesList := map[string]any{
		"favorites": map[string]any{
			"books": []any{
				lesmis,
				germinal,
			},
		},
	}

	favoritesListTitles := map[string]any{
		"favorites": map[string]any{
			"books": map[string]any{
				"Les Miserables": "Victor Hugo",
				"Germinal":       "Emile Zola",
				"Nil":            nil,
			},
		},
	}

	favoritesListElems := map[string]any{
		"favorites": map[string]any{
			"books": []any{
				map[string]any{"Les Miserables": "Victor Hugo"},
				map[string]any{"Germinal": "Emile Zola"},
			},
		},
	}

	favoritesListElemsTitles := map[string]any{
		"favorites": map[string]any{
			"books": []any{
				map[string]any{"Les Miserables": "Victor Hugo"},
				map[string]any{"Germinal": "Emile Zola"},
				map[string]any{"Nil": nil},
			},
		},
	}

	translations := map[string]any{
		"translations": map[string]any{
			"en": map[string]any{
				"title": "Title",
			},
			"fr": map[string]any{
				"title": "Titre",
			},
		},
	}

	It("can load an object", func() {
		book := &Book{}
		c := config.NewConfigFor(lesmis)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.InitConfig()).To(HaveOccurred())
		err := c.Unmarshal(Book{})
		Expect(err).To(HaveOccurred())

		Expect(c.Unmarshal(book)).NotTo(HaveOccurred())
		Expect(book.title).NotTo(BeNil())
		Expect(book.author).To(Equal("Victor Hugo"))
		Expect(book.pages).To(Equal(2783))
		Expect(book.released).To(BeTrue())
	})

	It("can load an object, using pointer", func() {
		book := &Book{}
		c := config.NewConfigFor(lesmis)
		Expect(c.LoadConfig(map[string]any{"title": nil})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.LoadConfig(map[string]any{"title": nil})).To(HaveOccurred())
		err := c.Unmarshal(Book{})
		Expect(err).To(HaveOccurred())

		Expect(c.Unmarshal(book)).NotTo(HaveOccurred())
		Expect(book.title).To(BeNil())
		Expect(book.author).To(Equal("Victor Hugo"))
		Expect(book.pages).To(Equal(2783))
		Expect(book.released).To(BeTrue())
	})

	It("can load an object from default", func() {
		book := &Book{}
		c := config.NewConfig()
		Expect(c.LoadDefaultConfig(lesmis)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.LoadDefaultConfig(lesmis)).To(HaveOccurred())
		err := c.Unmarshal(Book{})
		Expect(err).To(HaveOccurred())

		Expect(c.Unmarshal(book)).NotTo(HaveOccurred())
		Expect(book.author).To(Equal("Victor Hugo"))
		Expect(book.pages).To(Equal(2783))
		Expect(book.released).To(BeTrue())
	})

	It("can load an object containing slice", func() {
		elems := &BookElemsString{}
		c := config.NewConfigFor(favoritesTitles)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books[0]).To(Equal("Les Miserables"))
		Expect(elems.books[1]).To(Equal("Germinal"))
	})

	It("can load an object containing other objects", func() {
		elem := &BookElem{}
		c := config.NewConfigFor(favorite)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorite")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elem)).NotTo(HaveOccurred())
		Expect(elem.book.author).To(Equal("Victor Hugo"))
		Expect(elem.book.pages).To(Equal(2783))
		Expect(elem.book.released).To(BeTrue())
	})

	It("can load an object at a path, with profile", func() {
		elem := &BookElem{}
		c := config.NewConfig()
		Expect(c.LoadConfigForProfile(favoritesTitles, "test")).NotTo(HaveOccurred())
		Expect(c.LoadConfigForProfileAt(lesmis, "test", "favorite.books.lesmis.book")).NotTo(HaveOccurred())
		Expect(c.LoadConfigForProfileAt(germinal, "test", "favorite.books.germinal.book")).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"test"})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"test"})).To(HaveOccurred())
		Expect(c.LoadConfigForProfile(favoritesTitles, "test")).To(HaveOccurred())
		Expect(c.LoadConfigForProfileAt(lesmis, "test", "favorite.books.lesmis.book")).To(HaveOccurred())
		subkey, err := c.GetSubConfig("favorite.books.lesmis")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elem)).NotTo(HaveOccurred())
		Expect(elem.book.author).To(Equal("Victor Hugo"))
		Expect(elem.book.pages).To(Equal(2783))
		Expect(elem.book.released).To(BeTrue())
	})

	It("can load an object containing other objects using slice", func() {
		elems := &BookElemsSlice{}
		c := config.NewConfigFor(favoritesList)
		Expect(c.AddOverride("favorites.books.[1].released", "false")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(*elems.books[0].title).To(Equal("Les Miserables"))
		Expect(elems.books[1].released).To(BeFalse())
	})

	It("can load an object containing other objects using map", func() {
		elems := &BookElemsMapObject{}
		c := config.NewConfigFor(favorites)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(*elems.books["Les Miserables"].title).To(Equal("Les Miserables"))
	})

	It("can load an object containing other objects pointer using map", func() {
		elems := &BookElemsMapObjectPointer{}
		c := config.NewConfigFor(favorites)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(*elems.books["Les Miserables"].title).To(Equal("Les Miserables"))
	})
	It("can load an object using maps of maps", func() {
		type Favorites struct {
			favorites map[string]map[string]Book
		}
		elems := &Favorites{}
		c := config.NewConfigFor(favorites)
		Expect(c.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.favorites["books"]).To(HaveKey("Les Miserables"))
	})
	It("can load an object using slice of maps", func() {
		elems := &BookElemsMap{}
		c := config.NewConfigFor(favoritesListElems)
		Expect(c.AddOverride("favorites.books.[1].germinal", "emile zola")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books[0]["Les Miserables"]).To(Equal("Victor Hugo"))
		Expect(elems.books[1]["Germinal"]).To(Equal("emile zola"))
	})
	It("can load an object using slice of MapEntry", func() {
		elems := &BookElemsMapEntry{}
		c := config.NewConfigFor(favoritesListElems)
		Expect(c.AddOverride("favorites.books.[1].value", "emile zola")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books[0].Key()).To(Equal("Les Miserables"))
		Expect(elems.books[0].Value()).To(Equal("Victor Hugo"))
		Expect(elems.books[1].Value()).To(Equal("emile zola"))
	})
	It("can load an object using slice of MapEntry with struct pointers", func() {
		elems := &BookElemsMapEntryPointer{}
		c := config.NewConfigFor(map[string]any{
			"favorites": map[string]any{
				"books": []any{
					map[string]any{"Les Miserables": lesmis},
					map[string]any{"Germinal": germinal},
				},
			},
		})
		Expect(c.AddOverride("favorites.books.[0].value.pages", "3000")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books).To(HaveLen(2))
		Expect(elems.books[0].Key()).To(Equal("Les Miserables"))
		Expect(elems.books[0].Value()).NotTo(BeNil())
		Expect(elems.books[0].Value().author).To(Equal("Victor Hugo"))
		Expect(elems.books[0].Value().pages).To(Equal(3000))
		Expect(*elems.books[0].Value().title).To(Equal("Les Miserables"))
		Expect(elems.books[1].Key()).To(Equal("Germinal"))
		Expect(elems.books[1].Value()).NotTo(BeNil())
		Expect(elems.books[1].Value().author).To(Equal("Emile Zola"))
	})
	It("can handle nil struct pointer in MapEntry", func() {
		elems := &BookElemsMapEntryPointer{}
		c := config.NewConfigFor(map[string]any{
			"favorites": map[string]any{
				"books": []any{
					map[string]any{"Les Miserables": nil},
				},
			},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books).To(HaveLen(1))
		Expect(elems.books[0].Key()).To(Equal("Les Miserables"))
		Expect(elems.books[0].Value()).To(BeNil())
	})
	It("fails on invalid struct section in MapEntry pointer", func() {
		elems := &BookElemsMapEntryPointer{}
		c := config.NewConfigFor(map[string]any{
			"favorites": map[string]any{
				"books": []any{
					map[string]any{"Les Miserables": "not a struct"},
				},
			},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).To(HaveOccurred())
	})
	It("can load an object containing a pointer-to-struct field with nested section", func() {
		elem := &BookElemPointer{}
		c := config.NewConfigFor(map[string]any{
			"book": lesmis,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(elem)).NotTo(HaveOccurred())
		Expect(elem.book).NotTo(BeNil())
		Expect(elem.book.author).To(Equal("Victor Hugo"))
		Expect(elem.book.pages).To(Equal(2783))
	})
	It("can handle nil pointer-to-struct field in an object", func() {
		elem := &BookElemPointer{}
		c := config.NewConfigFor(map[string]any{
			"book": nil,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(elem)).NotTo(HaveOccurred())
		Expect(elem.book).To(BeNil())
	})
	It("fails when pointer-to-struct field has invalid type instead of nested section", func() {
		elem := &BookElemPointer{}
		c := config.NewConfigFor(map[string]any{
			"book": "invalid-not-a-map",
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(elem)).To(HaveOccurred())
	})
	It("fails when nested pointer-to-struct unmarshaling fails", func() {
		elem := &BookElemPointer{}
		c := config.NewConfigFor(map[string]any{
			"book": map[string]any{
				"pages": "not-an-int",
			},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(elem)).To(HaveOccurred())
	})
	It("can handle nil struct pointer in map", func() {
		elems := &BookElemsMapObjectPointer{}
		c := config.NewConfigFor(map[string]any{
			"favorites": map[string]any{
				"books": map[string]any{
					"Nil": nil,
				},
			},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())
		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books["Nil"]).To(BeNil())
	})
	It("fails when struct pointer in map has invalid section", func() {
		elems := &BookElemsMapObjectPointer{}
		c := config.NewConfigFor(map[string]any{
			"favorites": map[string]any{
				"books": map[string]any{
					"Bad": "not-a-map",
				},
			},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())
		Expect(subkey.Unmarshal(elems)).To(HaveOccurred())
	})
	It("can unmarshal convertible types such as int to uint and duration", func() {
		type NumericTypes struct {
			Count    uint16
			Duration time.Duration
		}
		target := &NumericTypes{}
		c := config.NewConfigFor(map[string]any{
			"Count":    42,
			"Duration": 0,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.Count).To(Equal(uint16(42)))
		Expect(target.Duration).To(Equal(time.Duration(0)))
	})
	It("can unmarshal numeric types within valid boundaries", func() {
		type BoundaryTypes struct {
			MinInt8   int8
			MaxInt8   int8
			MinUint16 uint16
			MaxUint16 uint16
		}
		target := &BoundaryTypes{}
		c := config.NewConfigFor(map[string]any{
			"MinInt8":   math.MinInt8,
			"MaxInt8":   math.MaxInt8,
			"MinUint16": 0,
			"MaxUint16": math.MaxUint16,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.MinInt8).To(Equal(int8(math.MinInt8)))
		Expect(target.MaxInt8).To(Equal(int8(math.MaxInt8)))
		Expect(target.MinUint16).To(Equal(uint16(0)))
		Expect(target.MaxUint16).To(Equal(uint16(math.MaxUint16)))
	})
	It("rejects negative-to-unsigned conversion", func() {
		type UnsignedTarget struct {
			Count uint16
		}
		target := &UnsignedTarget{}
		c := config.NewConfigFor(map[string]any{
			"Count": -1,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).To(HaveOccurred())
		Expect(target.Count).To(Equal(uint16(0)))
	})
	It("rejects oversized-to-uint16 conversion", func() {
		type UnsignedTarget struct {
			Count uint16
		}
		target := &UnsignedTarget{}
		c := config.NewConfigFor(map[string]any{
			"Count": 70000,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).To(HaveOccurred())
		Expect(target.Count).To(Equal(uint16(0)))
	})
	It("rejects out-of-range signed integer inputs", func() {
		type SignedTarget struct {
			SmallInt int8
		}
		target := &SignedTarget{}
		c := config.NewConfigFor(map[string]any{
			"SmallInt": 128,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).To(HaveOccurred())

		c2 := config.NewConfigFor(map[string]any{
			"SmallInt": -129,
		})
		Expect(c2.InitConfig()).NotTo(HaveOccurred())
		Expect(c2.Unmarshal(target)).To(HaveOccurred())
	})
	It("rejects oversized unsigned-to-signed conversion", func() {
		type Signed64Target struct {
			Val int64
		}
		target := &Signed64Target{}
		c := config.NewConfigFor(map[string]any{
			"Val": uint64(math.MaxUint64),
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).To(HaveOccurred())
	})
	It("preserves parsing errors and does not assign directly", func() {
		type DurationTarget struct {
			Duration time.Duration
		}
		target := &DurationTarget{Duration: time.Second * 5}
		c := config.NewConfigFor(map[string]any{
			"Duration": "invalid-duration-string",
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).To(HaveOccurred())
		Expect(target.Duration).To(Equal(time.Second * 5))
	})
	It("preserves UnmarshalText errors and does not assign directly", func() {
		type TextTarget struct {
			Custom FailingTextUnmarshaler
		}
		target := &TextTarget{Custom: FailingTextUnmarshaler{val: "original"}}
		c := config.NewConfigFor(map[string]any{
			"Custom": "invalid",
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).To(HaveOccurred())
		Expect(target.Custom.val).To(Equal("original"))
	})
	It("rejects unconvertible types in fallback", func() {
		type IntTarget struct {
			Age int
		}
		target := &IntTarget{}
		c := config.NewConfigFor(map[string]any{
			"Age": false,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).To(HaveOccurred())
	})
	It("allows non-numeric convertible types such as bool to defined bool type", func() {
		type MyBool bool
		type BoolTarget struct {
			Flag MyBool
		}
		target := &BoolTarget{}
		c := config.NewConfigFor(map[string]any{
			"Flag": true,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(bool(target.Flag)).To(BeTrue())
	})
	It("validates signed integer targets for int16, int32, and int", func() {
		type SignedTargets struct {
			I16 int16
			I32 int32
			I   int
		}
		target := &SignedTargets{}
		c := config.NewConfigFor(map[string]any{
			"I16": int(math.MinInt16),
			"I32": int(math.MinInt32),
			"I":   int64(math.MinInt),
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.I16).To(Equal(int16(math.MinInt16)))
		Expect(target.I32).To(Equal(int32(math.MinInt32)))
		Expect(target.I).To(Equal(math.MinInt))

		c1 := config.NewConfigFor(map[string]any{"I16": math.MaxInt16 + 1})
		Expect(c1.InitConfig()).NotTo(HaveOccurred())
		Expect(c1.Unmarshal(&SignedTargets{})).To(HaveOccurred())

		c2 := config.NewConfigFor(map[string]any{"I32": int64(math.MaxInt32 + 1)})
		Expect(c2.InitConfig()).NotTo(HaveOccurred())
		Expect(c2.Unmarshal(&SignedTargets{})).To(HaveOccurred())
	})
	It("converts float to signed integer and rejects out-of-range float", func() {
		type SignedFloatTarget struct {
			Val int16
		}
		target := &SignedFloatTarget{}
		c := config.NewConfigFor(map[string]any{
			"Val": float64(42.0),
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.Val).To(Equal(int16(42)))

		cOverflow := config.NewConfigFor(map[string]any{
			"Val": float64(1e6),
		})
		Expect(cOverflow.InitConfig()).NotTo(HaveOccurred())
		Expect(cOverflow.Unmarshal(target)).To(HaveOccurred())

		cNaN := config.NewConfigFor(map[string]any{
			"Val": math.NaN(),
		})
		Expect(cNaN.InitConfig()).NotTo(HaveOccurred())
		Expect(cNaN.Unmarshal(target)).To(HaveOccurred())

		type Signed64FloatTarget struct {
			Val int64
		}
		target64 := &Signed64FloatTarget{}
		cOverflow64 := config.NewConfigFor(map[string]any{
			"Val": float64(math.MaxInt64),
		})
		Expect(cOverflow64.InitConfig()).NotTo(HaveOccurred())
		Expect(cOverflow64.Unmarshal(target64)).To(HaveOccurred())

		cValid64 := config.NewConfigFor(map[string]any{
			"Val": float64(math.MaxInt64 - 2048),
		})
		Expect(cValid64.InitConfig()).NotTo(HaveOccurred())
		Expect(cValid64.Unmarshal(target64)).NotTo(HaveOccurred())
		Expect(target64.Val).To(Equal(int64(9223372036854773760)))

		cValidMin64 := config.NewConfigFor(map[string]any{
			"Val": float64(math.MinInt64),
		})
		Expect(cValidMin64.InitConfig()).NotTo(HaveOccurred())
		Expect(cValidMin64.Unmarshal(target64)).NotTo(HaveOccurred())
		Expect(target64.Val).To(Equal(int64(math.MinInt64)))
	})
	It("validates unsigned integer targets for uint8, uint32, uint64, and uint", func() {
		type UnsignedTargets struct {
			U8  uint8
			U32 uint32
			U64 uint64
			U   uint
		}
		target := &UnsignedTargets{}
		c := config.NewConfigFor(map[string]any{
			"U8":  int(math.MaxUint8),
			"U32": int(math.MaxUint16),
			"U64": int(100),
			"U":   int(100),
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.U8).To(Equal(uint8(math.MaxUint8)))
		Expect(target.U32).To(Equal(uint32(math.MaxUint16)))
		Expect(target.U64).To(Equal(uint64(100)))
		Expect(target.U).To(Equal(uint(100)))
	})
	It("validates unsigned-to-unsigned conversion and rejects overflow", func() {
		type SmallUnsignedTarget struct {
			U8 uint8
		}
		target := &SmallUnsignedTarget{}
		c := config.NewConfigFor(map[string]any{
			"U8": uint64(200),
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.U8).To(Equal(uint8(200)))

		cOverflow := config.NewConfigFor(map[string]any{
			"U8": uint64(500),
		})
		Expect(cOverflow.InitConfig()).NotTo(HaveOccurred())
		Expect(cOverflow.Unmarshal(target)).To(HaveOccurred())
	})
	It("converts float to unsigned integer and rejects negative or overflow float", func() {
		type UnsignedFloatTarget struct {
			Val uint16
		}
		target := &UnsignedFloatTarget{}
		c := config.NewConfigFor(map[string]any{
			"Val": float64(100.0),
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.Val).To(Equal(uint16(100)))

		cNeg := config.NewConfigFor(map[string]any{
			"Val": float64(-5.0),
		})
		Expect(cNeg.InitConfig()).NotTo(HaveOccurred())
		Expect(cNeg.Unmarshal(target)).To(HaveOccurred())

		cOverflow := config.NewConfigFor(map[string]any{
			"Val": float64(100000.0),
		})
		Expect(cOverflow.InitConfig()).NotTo(HaveOccurred())
		Expect(cOverflow.Unmarshal(target)).To(HaveOccurred())

		cNaN := config.NewConfigFor(map[string]any{
			"Val": math.NaN(),
		})
		Expect(cNaN.InitConfig()).NotTo(HaveOccurred())
		Expect(cNaN.Unmarshal(target)).To(HaveOccurred())

		type Unsigned64FloatTarget struct {
			Val uint64
		}
		targetU64 := &Unsigned64FloatTarget{}
		cOverflowU64 := config.NewConfigFor(map[string]any{
			"Val": float64(math.MaxUint64),
		})
		Expect(cOverflowU64.InitConfig()).NotTo(HaveOccurred())
		Expect(cOverflowU64.Unmarshal(targetU64)).To(HaveOccurred())

		cValidU64 := config.NewConfigFor(map[string]any{
			"Val": float64(math.MaxUint64 - 4096),
		})
		Expect(cValidU64.InitConfig()).NotTo(HaveOccurred())
		Expect(cValidU64.Unmarshal(targetU64)).NotTo(HaveOccurred())
		Expect(targetU64.Val).To(Equal(uint64(18446744073709547520)))
	})
	It("converts float types and rejects float32 overflow", func() {
		type FloatTargets struct {
			F32 float32
			F64 float64
		}
		target := &FloatTargets{}
		c := config.NewConfigFor(map[string]any{
			"F32": float64(3.14),
			"F64": 42,
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.F32).To(BeNumerically("~", float32(3.14), 0.001))
		Expect(target.F64).To(Equal(float64(42)))

		cOverflow := config.NewConfigFor(map[string]any{
			"F32": math.MaxFloat64,
		})
		Expect(cOverflow.InitConfig()).NotTo(HaveOccurred())
		Expect(cOverflow.Unmarshal(target)).To(HaveOccurred())
	})
	It("can duplicate default config", func() {
		elems := &BookElemsMapObject{}
		c := config.NewConfig()
		Expect(c.LoadDefaultConfig(favorites)).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfig("favorites.books", "books")).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("favorites.books", "test.books", "test")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfig("favorites.books", "books")).To(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("favorites.books", "test.books", "test")).To(HaveOccurred())
		Expect(c.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(*elems.books["Les Miserables"].title).To(Equal("Les Miserables"))
	})

	It("will not fail on nil slice/map", func() {
		nilElem := map[string]any{
			"favorites": map[string]any{
				"books": nil,
			},
		}
		c := config.NewConfigFor(nilElem)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(&BookElemsSlice{})).NotTo(HaveOccurred())
		Expect(subkey.Unmarshal(&BookElemsMapObject{})).NotTo(HaveOccurred())
	})

	It("can load an object containing map to string pointers", func() {
		elems := &BookElemsMapStringPointer{}
		c := config.NewConfigFor(favoritesListTitles)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books["Les Miserables"]).ToNot(BeNil())
		Expect(*elems.books["Les Miserables"]).To(Equal("Victor Hugo"))
	})

	It("can get sub keys", func() {
		book := &Book{}
		c := config.NewConfigFor(favorite)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorite.book")
		Expect(err).NotTo(HaveOccurred())
		Expect(subkey.Unmarshal(book)).NotTo(HaveOccurred())
		Expect(book.author).To(Equal("Victor Hugo"))
		Expect(book.pages).To(Equal(2783))
		Expect(book.released).To(BeTrue())
	})

	It("can load config at a level", func() {
		c := config.NewConfig()
		Expect(c.LoadConfigAt(lesmis, "favorites.book")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.LoadConfigAt(lesmis, "favorites.book")).To(HaveOccurred())
		book := &Book{}
		subkey, err := c.GetSubConfig("favorites.book")
		Expect(err).NotTo(HaveOccurred())
		Expect(subkey.Unmarshal(book)).NotTo(HaveOccurred())
		Expect(book.author).To(Equal("Victor Hugo"))
		Expect(book.pages).To(Equal(2783))
		Expect(book.released).To(BeTrue())
	})

	It("can load default config at a level", func() {
		c := config.NewConfig()
		Expect(c.LoadDefaultConfigAt(lesmis, "favorites.book")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.LoadDefaultConfigAt(lesmis, "favorites.book")).To(HaveOccurred())
		book := &Book{}
		subkey, err := c.GetSubConfig("favorites.book")
		Expect(err).NotTo(HaveOccurred())
		Expect(subkey.Unmarshal(book)).NotTo(HaveOccurred())
		Expect(book.author).To(Equal("Victor Hugo"))
		Expect(book.pages).To(Equal(2783))
		Expect(book.released).To(BeTrue())
	})

	It("can use overrides", func() {
		book := &Book{}
		c := config.NewConfigFor(favorite)
		Expect(c.AddOverride("favorite.book.author", "victor hugo")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.AddOverride("favorite.book.author", "victor hugo")).To(HaveOccurred())
		Expect(c.GetConfigValue("favorite.book.author")).To(Equal("victor hugo"))
		subkey, err := c.GetSubConfig("favorite.book")
		Expect(err).NotTo(HaveOccurred())
		Expect(subkey.Unmarshal(book)).NotTo(HaveOccurred())
		Expect(book.author).To(Equal("victor hugo"))
	})

	It("can load from FS", func() {
		c := config.NewConfig()
		Expect(c.AddConfigFS(testdata)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.AddConfigFS(testdata)).To(HaveOccurred())

		elem := &BookElem{}
		subkey, err := c.GetSubConfig("favorite")
		Expect(err).NotTo(HaveOccurred())
		err = subkey.Unmarshal(BookElem{})
		Expect(err).To(HaveOccurred())

		Expect(subkey.Unmarshal(elem)).NotTo(HaveOccurred())
		Expect(elem.book.author).To(Equal("Victor Hugo"))
	})

	It("can load from FS to default", func() {
		c := config.NewConfig()
		Expect(c.AddDefaultConfigFS(testdata)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.AddDefaultConfigFS(testdata)).To(HaveOccurred())

		elem := &BookElem{}
		subkey, err := c.GetSubConfig("favorite")
		Expect(err).NotTo(HaveOccurred())
		err = subkey.Unmarshal(BookElem{})
		Expect(err).To(HaveOccurred())

		Expect(subkey.Unmarshal(elem)).NotTo(HaveOccurred())
		Expect(elem.book.author).To(Equal("Victor Hugo"))
		c.Reset()
	})

	It("can load from FS with profile", func() {
		c := config.NewConfig()
		Expect(c.AddConfigFS(testdata)).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"test"})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.ActiveProfiles()).To(Equal([]string{"test"}))

		elem := &BookElem{}
		subkey, err := c.GetSubConfig("favorite")
		Expect(err).NotTo(HaveOccurred())
		err = subkey.Unmarshal(BookElem{})
		Expect(err).To(HaveOccurred())

		Expect(subkey.Unmarshal(elem)).NotTo(HaveOccurred())
		Expect(elem.book.author).To(Equal("Emile Zola"))
	})

	It("can get a value", func() {
		c := config.NewConfigFor(lesmis)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		author, err := c.GetConfigValue("author")
		Expect(err).NotTo(HaveOccurred())
		Expect(author).To(Equal("Victor Hugo"))
		c.Reset()
		Expect(c.LoadConfig(favorite)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		author, err = c.GetConfigValue("favorite.book.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(author).To(Equal("Victor Hugo"))
	})
	It("can load map keys", func() {
		c := config.NewConfigFor(translations)
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		en, err := c.GetConfigValue("translations.en.title")
		Expect(err).NotTo(HaveOccurred())
		Expect(en).NotTo(BeEmpty())
		Expect(en).To(Equal("Title"))

		fr, err := c.GetConfigValue("translations.fr.title")
		Expect(err).NotTo(HaveOccurred())
		Expect(fr).NotTo(BeEmpty())
		Expect(fr).To(Equal("Titre"))

		trans := &TranslationMap{}
		subkey, err := c.GetSubConfig("translations")
		Expect(err).NotTo(HaveOccurred())
		err = subkey.Unmarshal(trans)
		Expect(err).NotTo(HaveOccurred())

		Expect(trans.en).NotTo(BeEmpty(), "EN")
		Expect(trans.fr).NotTo(BeEmpty(), "FR")
	})

	It("can return an error if a key does not exists", func() {
		c := config.NewConfigFor(lesmis)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		_, err := c.GetConfigValue("book")
		Expect(err).To(HaveOccurred())
		Expect(c.Unmarshal(Book{})).To(HaveOccurred())
		c.Reset()
		Expect(c.LoadConfig(favorite)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		_, err = c.GetConfigValue("favorite.books")
		Expect(err).To(HaveOccurred())
		_, err = c.GetSubConfig("favorite.books")
		Expect(err).To(HaveOccurred())
		_, err = c.GetSubConfig("favorite.book.title")
		Expect(err).To(HaveOccurred())
		_, err = c.GetSubConfig("favorites")
		Expect(err).To(HaveOccurred())
		_, err = c.GetSubConfig("favorite.book")
		Expect(err).NotTo(HaveOccurred())
	})

	It("can error on validation", func() {
		book := &Book{}
		c := config.NewConfigFor(lesmis)
		Expect(c.LoadConfig(map[string]any{"pages": 0})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		err := c.Unmarshal(book)
		Expect(err).To(HaveOccurred())
	})

	It("can error on deep validation", func() {
		favs := map[string]any{
			"favorites": map[string]any{
				"books": []any{
					lesmis,
					map[string]any{
						"title":    "Germinal",
						"author":   "Emile Zola",
						"pages":    0,
						"released": true,
					},
				},
			},
		}

		elems := &BookElemsSlice{}
		c := config.NewConfigFor(favs)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).To(HaveOccurred())
	})

	Context("It will error if key conversion fail", func() {
		It("on direct key", func() {
			c := config.NewConfigFor(lesmis)
			Expect(c.LoadConfigAt(map[string]any{"released": "released"}, "favorite.book")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			book := &Book{}
			subkey, err := c.GetSubConfig("favorite.book")
			Expect(err).NotTo(HaveOccurred())
			err = subkey.Unmarshal(book)
			Expect(err).To(HaveOccurred())
		})
		It("On struct", func() {
			c := config.NewConfigFor(favorite)
			Expect(c.LoadConfigAt(map[string]any{"released": "released"}, "favorite.book")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			book := &BookElem{}
			subkey, err := c.GetSubConfig("favorite")
			Expect(err).NotTo(HaveOccurred())
			err = subkey.Unmarshal(book)
			Expect(err).To(HaveOccurred())
		})
		It("On slice of struct", func() {
			elems := &BookElemsSlice{}
			c := config.NewConfigFor(favoritesList)
			Expect(c.AddOverride("favorites.books.[1].released", "release")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			subkey, err := c.GetSubConfig("favorites")
			Expect(err).NotTo(HaveOccurred())
			Expect(subkey.Unmarshal(elems)).To(HaveOccurred())
		})
		It("On slice of maps", func() {
			elems := &BookElemsMap{}
			c := config.NewConfigFor(favoritesListElemsTitles)
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			subkey, err := c.GetSubConfig("favorites")
			Expect(err).NotTo(HaveOccurred())
			Expect(subkey.Unmarshal(elems)).To(HaveOccurred())
		})
		It("On slice of element", func() {
			c := config.NewConfigFor(map[string]any{
				"data": map[string]any{
					"bools": []any{
						"true",
						"any",
					},
				},
			})
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			data := struct {
				bools []bool
			}{
				bools: []bool{},
			}
			subkey, err := c.GetSubConfig("data")
			Expect(err).NotTo(HaveOccurred())
			Expect(subkey.Unmarshal(&data)).To(HaveOccurred())
		})
		It("On map of struct", func() {
			elems := &BookElemsMapObject{}
			c := config.NewConfigFor(favorites)
			Expect(c.LoadConfigAt(map[string]any{
				"Les Miserables": map[string]any{
					"released": "released",
				},
			}, "favorites.books")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			subkey, err := c.GetSubConfig("favorites")
			Expect(err).NotTo(HaveOccurred())

			Expect(subkey.Unmarshal(elems)).To(HaveOccurred())
		})
		It("On map of struct pointer", func() {
			elems := &BookElemsMapObjectPointer{}
			c := config.NewConfigFor(favorites)
			Expect(c.LoadConfigAt(map[string]any{
				"Les Miserables": map[string]any{
					"released": "released",
				},
			}, "favorites.books")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			subkey, err := c.GetSubConfig("favorites")
			Expect(err).NotTo(HaveOccurred())

			Expect(subkey.Unmarshal(elems)).To(HaveOccurred())
		})
		It("On map of element", func() {
			c := config.NewConfigFor(map[string]any{
				"data": map[string]any{
					"bools": map[string]any{
						"true": "true",
						"any":  "any",
					},
				},
			})
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			data := struct {
				bools map[string]bool
			}{
				bools: map[string]bool{},
			}
			subkey, err := c.GetSubConfig("data")
			Expect(err).NotTo(HaveOccurred())
			Expect(subkey.Unmarshal(&data)).To(HaveOccurred())
		})
	})

	It("will not error if a key is not a slice as expected", func() {
		elems := &BookElemsSlice{}
		c := config.NewConfigFor(favorites)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
	})

	It("will not error if a key is not a slice of struct as expected", func() {
		elems := &BookElemsSlice{}
		c := config.NewConfigFor(favoritesTitles)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
	})

	It("will not error if a key is not a slice of maps", func() {
		elems := &BookElemsMap{}
		c := config.NewConfigFor(favoritesTitles)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		subkey, err := c.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())

		Expect(subkey.Unmarshal(elems)).NotTo(HaveOccurred())
	})
	It("can error if validation fails", func() {
		c := config.NewConfigFor(lesmis)
		Expect(c.LoadConfigAt(map[string]any{"pages": 0}, "favorite.book")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		book := &Book{}
		subkey, err := c.GetSubConfig("favorite.book")
		Expect(err).NotTo(HaveOccurred())
		err = subkey.Unmarshal(book)
		Expect(err).To(HaveOccurred())
	})

	It("will fail getting an object as value", func() {
		c := config.NewConfigFor(favoritesList)
		Expect(c.AddOverride("favorites.books.1.released", "release")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		_, err := c.GetConfigValue("favorites.books.1.released")
		Expect(err).NotTo(HaveOccurred())
		_, err = c.GetConfigValue("favorites.books")
		Expect(err).To(HaveOccurred())
	})

	It("will error loading a map as a slice", func() {
		c := config.NewConfigFor(favoritesTitles)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		_, err := c.GetSubConfig("favorites.books.Germinal")
		Expect(err).To(HaveOccurred())
		_, err = c.GetConfigValue("favorites.books.released.Germinal")
		Expect(err).To(HaveOccurred())
	})

	It("can set a custom logger", func() {
		c := config.NewConfig()
		initialLogger := config.GetConfigLogger(c)
		Expect(initialLogger).NotTo(BeNil())

		c.SetLogger(nil)
		Expect(config.GetConfigLogger(c)).To(BeIdenticalTo(initialLogger))

		customLogger := logger.NewLogger()
		c.SetLogger(customLogger)
		Expect(config.GetConfigLogger(c)).To(BeIdenticalTo(customLogger))
	})

	It("can clear result and allow reinitialization", func() {
		c := config.NewConfigFor(favorite)
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		v, err := c.GetConfigValue("favorite.book.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("Victor Hugo"))

		c.Clear()
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		v, err = c.GetConfigValue("favorite.book.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("Victor Hugo"))
	})

	It("reuses parent logger in GetSubConfig and creates independent logger in NewConfig", func() {
		c1 := config.NewConfig()
		c2 := config.NewConfig()
		Expect(config.GetConfigLogger(c1)).NotTo(BeNil())
		Expect(config.GetConfigLogger(c2)).NotTo(BeNil())
		Expect(config.GetConfigLogger(c1)).NotTo(BeIdenticalTo(config.GetConfigLogger(c2)))

		customLogger := logger.NewLogger()
		c1.SetLogger(customLogger)
		Expect(config.GetConfigLogger(c1)).To(BeIdenticalTo(customLogger))

		Expect(c1.LoadConfig(favorite)).NotTo(HaveOccurred())
		Expect(c1.InitConfig()).NotTo(HaveOccurred())

		sub, err := c1.GetSubConfig("favorite")
		Expect(err).NotTo(HaveOccurred())
		Expect(config.GetConfigLogger(sub)).To(BeIdenticalTo(customLogger))
	})

	It("ensures subconfiguration uses independent copies and Clear does not mutate parent or prevent reinitialization", func() {
		parent := config.NewConfigFor(favorite)
		Expect(parent.InitConfig()).NotTo(HaveOccurred())

		sub, err := parent.GetSubConfig("favorite")
		Expect(err).NotTo(HaveOccurred())

		val, err := sub.GetConfigValue("book.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(val).To(Equal("Victor Hugo"))

		// Clearing subconfiguration should not mutate the parent's nested map
		sub.Clear()
		parentVal, err := parent.GetConfigValue("favorite.book.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(parentVal).To(Equal("Victor Hugo"))

		// Clearing subconfiguration should not prevent reinitialization
		Expect(sub.InitConfig()).NotTo(HaveOccurred())
		reinitVal, err := sub.GetConfigValue("book.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(reinitVal).To(Equal("Victor Hugo"))
	})

	It("deep-clones nested maps and slices so child LoadConfig updates cannot mutate parent configuration", func() {
		cfg := map[string]any{
			"service": map[string]any{
				"database": map[string]any{
					"host": "localhost",
					"port": 5432,
				},
				"tags": []any{"primary", "v1"},
				"servers": []any{
					map[string]any{"name": "srv1"},
				},
			},
		}
		parent := config.NewConfigFor(cfg)
		Expect(parent.InitConfig()).NotTo(HaveOccurred())

		child, err := parent.GetSubConfig("service")
		Expect(err).NotTo(HaveOccurred())

		// Update child database host via LoadConfig merge
		Expect(child.LoadConfig(map[string]any{
			"database": map[string]any{
				"host": "remotehost",
			},
		})).NotTo(HaveOccurred())

		// Parent database host must remain unchanged
		pHost, err := parent.GetConfigValue("service.database.host")
		Expect(err).NotTo(HaveOccurred())
		Expect(pHost).To(Equal("localhost"))

		pPort, err := parent.GetConfigValue("service.database.port")
		Expect(err).NotTo(HaveOccurred())
		Expect(pPort).To(Equal("5432"))

		// Child reflects the updated value after initialization
		Expect(child.InitConfig()).NotTo(HaveOccurred())
		cHost, err := child.GetConfigValue("database.host")
		Expect(err).NotTo(HaveOccurred())
		Expect(cHost).To(Equal("remotehost"))

		cPort, err := child.GetConfigValue("database.port")
		Expect(err).NotTo(HaveOccurred())
		Expect(cPort).To(Equal("5432"))

		// Ensure deep clone handles nil map and nil slice
		Expect(config.DeepCloneMap(nil)).To(BeNil())
		Expect(config.DeepCloneSlice(nil)).To(BeNil())
	})

	It("handles filesystem walk errors without panic and returns error in YamlConfigFSLoader", func() {
		loader := &config.YamlConfigFSLoader{}
		called := false
		err := loader.ParseConfigurationFilesystem(failingFS{}, func(_ map[string]any, _ string) {
			called = true
		})
		Expect(err).To(HaveOccurred())
		Expect(called).To(BeFalse())

		c := config.NewConfig()
		Expect(c.AddConfigFS(failingFS{})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).To(HaveOccurred())
	})

	It("returns error for malformed YAML files and propagates through InitConfig", func() {
		malformedFS := fstest.MapFS{
			"application.yaml": &fstest.MapFile{
				Data: []byte("invalid: [yaml: foo"),
			},
		}
		loader := &config.YamlConfigFSLoader{}
		err := loader.ParseConfigurationFilesystem(malformedFS, func(_ map[string]any, _ string) {})
		Expect(err).To(HaveOccurred())

		c := config.NewConfig()
		Expect(c.AddConfigFS(malformedFS)).NotTo(HaveOccurred())
		Expect(c.InitConfig()).To(HaveOccurred())

		cDefault := config.NewConfig()
		Expect(cDefault.AddDefaultConfigFS(malformedFS)).NotTo(HaveOccurred())
		Expect(cDefault.InitConfig()).To(HaveOccurred())
	})

	It("returns error when reading configuration file fails", func() {
		loader := &config.YamlConfigFSLoader{}
		err := loader.ParseConfigurationFilesystem(unreadableFileFS{FS: testdata}, func(_ map[string]any, _ string) {})
		Expect(err).To(HaveOccurred())
	})

	It("does not mutate base configuration when merging profile configs, preserving it across Clear and reinit", func() {
		c := config.NewConfig()
		Expect(c.LoadConfig(map[string]any{
			"server": map[string]any{
				"host": "basehost",
				"port": 8080,
			},
		})).NotTo(HaveOccurred())
		Expect(c.LoadConfigForProfile(map[string]any{
			"server": map[string]any{
				"host": "profilehost",
			},
		}, "prod")).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"prod"})).NotTo(HaveOccurred())

		Expect(c.InitConfig()).NotTo(HaveOccurred())
		host, err := c.GetConfigValue("server.host")
		Expect(err).NotTo(HaveOccurred())
		Expect(host).To(Equal("profilehost"))

		c.Clear()
		Expect(c.SetActiveProfiles([]string{})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		host, err = c.GetConfigValue("server.host")
		Expect(err).NotTo(HaveOccurred())
		Expect(host).To(Equal("basehost"))
	})

	It("does not mutate profile configuration when merging into result", func() {
		c := config.NewConfig()
		Expect(c.LoadConfig(map[string]any{
			"app": map[string]any{
				"env": "base",
			},
		})).NotTo(HaveOccurred())
		Expect(c.LoadConfigForProfile(map[string]any{
			"app": map[string]any{
				"env": "dev",
			},
		}, "dev")).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		val, err := c.GetConfigValue("app.env")
		Expect(err).NotTo(HaveOccurred())
		Expect(val).To(Equal("dev"))

		c.Clear()
		Expect(c.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		val, err = c.GetConfigValue("app.env")
		Expect(err).NotTo(HaveOccurred())
		Expect(val).To(Equal("dev"))
	})

	It("parses valid YAML configuration filenames and skips invalid or trailing-suffix files", func() {
		fsys := fstest.MapFS{
			// Valid base and profile filenames
			"a.yaml":              &fstest.MapFile{Data: []byte("file: a.yaml")},
			"v1.yaml":             &fstest.MapFile{Data: []byte("file: v1.yaml")},
			"app2.yml":            &fstest.MapFile{Data: []byte("file: app2.yml")},
			"app_2.yaml":          &fstest.MapFile{Data: []byte("file: app_2.yaml")},
			"app-prod.yaml":       &fstest.MapFile{Data: []byte("file: app-prod.yaml")},
			"a-dev.yml":           &fstest.MapFile{Data: []byte("file: a-dev.yml")},
			"app2-us-east-1.yaml": &fstest.MapFile{Data: []byte("file: app2-us-east-1.yaml")},
			"app-v1.0.yaml":       &fstest.MapFile{Data: []byte("file: app-v1.0.yaml")},
			"my-app.yaml":         &fstest.MapFile{Data: []byte("file: my-app.yaml")},

			// Invalid filenames that must be skipped
			"app.yaml.bak":      &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"app-prod.yaml.bak": &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"app.yml.orig":      &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"app-.yaml":         &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"App.yaml":          &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"1app.yaml":         &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"_app.yaml":         &fstest.MapFile{Data: []byte("invalid: [yaml")},
			".yaml":             &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"app.yaaml":         &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"app.YAML":          &fstest.MapFile{Data: []byte("invalid: [yaml")},
			"notread.txt":       &fstest.MapFile{Data: []byte("invalid: [yaml")},
		}

		loaded := map[string]string{}
		loader := &config.YamlConfigFSLoader{}
		err := loader.ParseConfigurationFilesystem(fsys, func(m map[string]any, profile string) {
			file, ok := m["file"].(string)
			Expect(ok).To(BeTrue())
			loaded[file] = profile
		})
		Expect(err).NotTo(HaveOccurred())

		Expect(loaded).To(Equal(map[string]string{
			"a.yaml":              "",
			"v1.yaml":             "",
			"app2.yml":            "",
			"app_2.yaml":          "",
			"app-prod.yaml":       "prod",
			"a-dev.yml":           "dev",
			"app2-us-east-1.yaml": "us-east-1",
			"app-v1.0.yaml":       "v1.0",
			"my-app.yaml":         "app",
		}))
	})

	It("creates independent validators per Config, shares parent validator in GetSubConfig, and preserves it across Clear and Reset", func() {
		c1 := config.NewConfig()
		c2 := config.NewConfig()
		v1 := config.GetConfigValidator(c1)
		v2 := config.GetConfigValidator(c2)
		Expect(v1).NotTo(BeNil())
		Expect(v2).NotTo(BeNil())
		Expect(v1).NotTo(BeIdenticalTo(v2))

		Expect(c1.LoadConfig(favorite)).NotTo(HaveOccurred())
		Expect(c1.InitConfig()).NotTo(HaveOccurred())

		sub, err := c1.GetSubConfig("favorite")
		Expect(err).NotTo(HaveOccurred())
		Expect(config.GetConfigValidator(sub)).To(BeIdenticalTo(v1))

		c1.Clear()
		Expect(config.GetConfigValidator(c1)).To(BeIdenticalTo(v1))
		c1.Reset()
		Expect(config.GetConfigValidator(c1)).To(BeIdenticalTo(v1))
	})

	It("propagates overrides into nested maps and scalar maps", func() {
		type Favorites struct {
			favorites map[string]map[string]Book
		}
		elems := &Favorites{}
		c := config.NewConfigFor(favorites)
		Expect(c.AddOverride("favorites.books.germinal.author", "E. Zola")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.favorites["books"]["Germinal"].author).To(Equal("E. Zola"))

		trans := &TranslationMap{}
		cTrans := config.NewConfigFor(translations)
		Expect(cTrans.AddOverride("translations.en.title", "Overridden Title")).NotTo(HaveOccurred())
		Expect(cTrans.InitConfig()).NotTo(HaveOccurred())
		sub, err := cTrans.GetSubConfig("translations")
		Expect(err).NotTo(HaveOccurred())
		Expect(sub.Unmarshal(trans)).NotTo(HaveOccurred())
		Expect(trans.en["title"]).To(Equal("Overridden Title"))
	})

	It("skips missing nested struct fields and non-map entries in nested maps", func() {
		type OptionalNested struct {
			book Book
		}
		target := &OptionalNested{
			book: Book{pages: 1},
		}
		c := config.NewConfigFor(map[string]any{})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.book.pages).To(Equal(1))

		type NestedMap struct {
			groups map[string]map[string]string
		}
		nm := &NestedMap{}
		cMap := config.NewConfigFor(map[string]any{
			"groups": map[string]any{
				"valid":   map[string]any{"k": "v"},
				"invalid": "not-a-map",
			},
		})
		Expect(cMap.InitConfig()).NotTo(HaveOccurred())
		Expect(cMap.Unmarshal(nm)).NotTo(HaveOccurred())
		Expect(nm.groups).To(HaveKey("valid"))
		Expect(nm.groups).NotTo(HaveKey("invalid"))
		Expect(nm.groups["valid"]["k"]).To(Equal("v"))

		// Sequence-valued entries on struct, struct-pointer, and map fields return InvalidTypeKeyError;
		// explicit null entries leave them unset.
		type NestedMapAndPtr struct {
			book *Book
			tags map[string]string
		}
		cSeqPtr := config.NewConfigFor(map[string]any{
			"book": []any{"not", "a", "map"},
		})
		Expect(cSeqPtr.InitConfig()).NotTo(HaveOccurred())
		seqTarget := &NestedMapAndPtr{}
		seqErr := cSeqPtr.Unmarshal(seqTarget)
		Expect(seqErr).To(HaveOccurred())
		Expect(seqErr.Name()).To(Equal("InvalidTypeKeyError"))
		Expect(seqTarget.book).To(BeNil())

		cSeqMap := config.NewConfigFor(map[string]any{
			"tags": []any{"not", "a", "map"},
		})
		Expect(cSeqMap.InitConfig()).NotTo(HaveOccurred())
		mapTarget := &NestedMapAndPtr{}
		mapErr := cSeqMap.Unmarshal(mapTarget)
		Expect(mapErr).To(HaveOccurred())
		Expect(mapErr.Name()).To(Equal("InvalidTypeKeyError"))
		Expect(mapTarget.tags).To(BeNil())

		cSeqStruct := config.NewConfigFor(map[string]any{
			"book": []any{"not", "a", "map"},
		})
		Expect(cSeqStruct.InitConfig()).NotTo(HaveOccurred())
		structTarget := &OptionalNested{book: Book{pages: 1}}
		structErr := cSeqStruct.Unmarshal(structTarget)
		Expect(structErr).To(HaveOccurred())
		Expect(structErr.Name()).To(Equal("InvalidTypeKeyError"))
		Expect(structTarget.book.pages).To(Equal(1))

		cNullSections := config.NewConfigFor(map[string]any{
			"book": nil,
			"tags": nil,
		})
		Expect(cNullSections.InitConfig()).NotTo(HaveOccurred())
		nullMapTarget := &NestedMapAndPtr{}
		Expect(cNullSections.Unmarshal(nullMapTarget)).NotTo(HaveOccurred())
		Expect(nullMapTarget.book).To(BeNil())
		Expect(nullMapTarget.tags).To(BeNil())

		nullStructTarget := &OptionalNested{book: Book{pages: 1}}
		Expect(cNullSections.Unmarshal(nullStructTarget)).NotTo(HaveOccurred())
		Expect(nullStructTarget.book.pages).To(Equal(1))

		validMapCfg, err := cMap.GetMapSubConfig("groups")
		Expect(err).NotTo(HaveOccurred())
		Expect(validMapCfg.IsWrappedSlice()).To(BeFalse())
	})

	It("returns lookup errors for empty paths and out-of-bounds slice indices", func() {
		c := config.NewConfigFor(favoritesList)
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		_, err := c.GetSubConfig("")
		Expect(err).To(HaveOccurred())
		_, err = c.GetSubConfig("---")
		Expect(err).To(HaveOccurred())
		_, err = c.GetConfigValue("")
		Expect(err).To(HaveOccurred())
		_, err = c.GetConfigValue("---")
		Expect(err).To(HaveOccurred())

		author, err := c.GetConfigValue("favorites.books.[0].author")
		Expect(err).NotTo(HaveOccurred())
		Expect(author).To(Equal("Victor Hugo"))

		_, err = c.GetSubConfig("favorites.books.[5]")
		Expect(err).To(HaveOccurred())
		_, err = c.GetConfigValue("favorites.books.[5].author")
		Expect(err).To(HaveOccurred())
	})

	It("rejects nil, typed-nil, and non-struct pointer targets in Unmarshal", func() {
		c := config.NewConfigFor(lesmis)
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.Unmarshal(nil)).To(HaveOccurred())
		var nilBook *Book
		Expect(c.Unmarshal(nilBook)).To(HaveOccurred())
		Expect(c.Unmarshal(new(int))).To(HaveOccurred())
	})

	It("decodes string-backed and sequence-backed []byte fields", func() {
		type BytePayload struct {
			payload []byte
			seq     []byte
			missing []byte
		}
		target := &BytePayload{}
		c := config.NewConfigFor(map[string]any{
			"payload": "abc",
			"seq":     []any{65, 66},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.payload).To(Equal([]byte("abc")))
		Expect(target.seq).To(Equal([]byte{65, 66}))
		Expect(target.missing).To(BeNil())

		overridden := &BytePayload{}
		cOver := config.NewConfigFor(map[string]any{
			"seq": []any{65, 66},
		})
		Expect(cOver.AddOverride("seq", "xyz")).NotTo(HaveOccurred())
		Expect(cOver.InitConfig()).NotTo(HaveOccurred())
		Expect(cOver.Unmarshal(overridden)).NotTo(HaveOccurred())
		Expect(overridden.seq).To(Equal([]byte("xyz")))
	})

	It("decodes TextUnmarshaler slice elements and pointer-receiver TextUnmarshaler map values", func() {
		type TokenSliceTarget struct {
			tokens []FailingTextUnmarshaler
		}
		sliceTarget := &TokenSliceTarget{}
		cSlice := config.NewConfigFor(map[string]any{
			"tokens": []any{"blue", "red"},
		})
		Expect(cSlice.InitConfig()).NotTo(HaveOccurred())
		Expect(cSlice.Unmarshal(sliceTarget)).NotTo(HaveOccurred())
		Expect(sliceTarget.tokens).To(Equal([]FailingTextUnmarshaler{{val: "blue"}, {val: "red"}}))

		type TokenMapPtrTarget struct {
			tokens map[string]*FailingTextUnmarshaler
		}
		mapTarget := &TokenMapPtrTarget{}
		cMap := config.NewConfigFor(map[string]any{
			"tokens": map[string]any{
				"primary": "blue",
			},
		})
		Expect(cMap.InitConfig()).NotTo(HaveOccurred())
		Expect(cMap.Unmarshal(mapTarget)).NotTo(HaveOccurred())
		Expect(mapTarget.tokens["primary"]).NotTo(BeNil())
		Expect(mapTarget.tokens["primary"].val).To(Equal("blue"))
	})

	It("handles literal hyphenated map keys, skips non-map entries, and propagates nested map errors", func() {
		type HyphenMaps struct {
			structs  map[string]Book
			pointers map[string]*Book
			nested   map[string]map[string]any
		}
		target := &HyphenMaps{}
		c := config.NewConfigFor(map[string]any{
			"structs": map[string]any{
				"eu-west-1": lesmis,
				"skip-me":   "not-a-map",
			},
			"pointers": map[string]any{
				"eu-west-1": germinal,
				"empty":     nil,
			},
			"nested": map[string]any{
				"eu-west-1": map[string]any{"zone": "a"},
				"bad-slice": []any{"x"},
			},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.structs).To(HaveKey("eu-west-1"))
		Expect(target.structs).NotTo(HaveKey("skip-me"))
		Expect(target.structs["eu-west-1"].author).To(Equal("Victor Hugo"))
		Expect(target.pointers["eu-west-1"]).NotTo(BeNil())
		Expect(target.pointers["eu-west-1"].author).To(Equal("Emile Zola"))
		Expect(target.pointers).To(HaveKey("empty"))
		Expect(target.pointers["empty"]).To(BeNil())
		Expect(target.nested).To(HaveKey("eu-west-1"))
		Expect(target.nested).NotTo(HaveKey("bad-slice"))

		type NestedBoolMap struct {
			groups map[string]map[string]bool
		}
		errTarget := &NestedBoolMap{}
		cErr := config.NewConfigFor(map[string]any{
			"groups": map[string]any{
				"g1": map[string]any{"enabled": "invalid"},
			},
		})
		Expect(cErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cErr.Unmarshal(errTarget)).To(HaveOccurred())
		Expect(errTarget.groups).To(BeNil())
	})

	It("converts scalar and composite map keys and returns conversion errors before insertion", func() {
		type PortMap struct {
			ports map[uint16]string
		}
		okPorts := &PortMap{}
		cOk := config.NewConfigFor(map[string]any{
			"ports": map[string]any{"80": "http"},
		})
		Expect(cOk.InitConfig()).NotTo(HaveOccurred())
		Expect(cOk.Unmarshal(okPorts)).NotTo(HaveOccurred())
		Expect(okPorts.ports[80]).To(Equal("http"))

		cBadScalar := config.NewConfigFor(map[string]any{
			"ports": map[string]any{"http": "80"},
		})
		Expect(cBadScalar.InitConfig()).NotTo(HaveOccurred())
		Expect(cBadScalar.Unmarshal(&PortMap{})).To(HaveOccurred())

		type Region string
		type RegionMaps struct {
			structs  map[Region]Book
			pointers map[Region]*Book
			nested   map[Region]map[string]string
		}
		regionTarget := &RegionMaps{}
		cRegion := config.NewConfigFor(map[string]any{
			"structs": map[string]any{
				"east": lesmis,
			},
			"pointers": map[string]any{
				"east": germinal,
				"none": nil,
			},
			"nested": map[string]any{
				"east": map[string]any{"host": "db.local"},
			},
		})
		Expect(cRegion.InitConfig()).NotTo(HaveOccurred())
		Expect(cRegion.Unmarshal(regionTarget)).NotTo(HaveOccurred())
		Expect(regionTarget.structs[Region("east")].author).To(Equal("Victor Hugo"))
		Expect(regionTarget.pointers[Region("east")].author).To(Equal("Emile Zola"))
		Expect(regionTarget.pointers[Region("none")]).To(BeNil())
		Expect(regionTarget.nested[Region("east")]["host"]).To(Equal("db.local"))

		type BadStructKey struct {
			items map[uint16]Book
		}
		badStruct := &BadStructKey{}
		cBadStruct := config.NewConfigFor(map[string]any{
			"items": map[string]any{"bad": lesmis},
		})
		Expect(cBadStruct.InitConfig()).NotTo(HaveOccurred())
		Expect(cBadStruct.Unmarshal(badStruct)).To(HaveOccurred())
		Expect(badStruct.items).To(BeNil())

		type BadPtrKey struct {
			items map[uint16]*Book
		}
		badPtr := &BadPtrKey{}
		cBadPtr := config.NewConfigFor(map[string]any{
			"items": map[string]any{"bad": germinal},
		})
		Expect(cBadPtr.InitConfig()).NotTo(HaveOccurred())
		Expect(cBadPtr.Unmarshal(badPtr)).To(HaveOccurred())
		Expect(badPtr.items).To(BeNil())

		type BadNestedKey struct {
			items map[uint16]map[string]string
		}
		badNested := &BadNestedKey{}
		cBadNested := config.NewConfigFor(map[string]any{
			"items": map[string]any{"bad": map[string]any{"k": "v"}},
		})
		Expect(cBadNested.InitConfig()).NotTo(HaveOccurred())
		Expect(cBadNested.Unmarshal(badNested)).To(HaveOccurred())
		Expect(badNested.items).To(BeNil())
	})

	It("preserves object-form elements alongside text-form elements for TextUnmarshaler slices and pointer maps", func() {
		type TokenSliceTarget struct {
			tokens []FailingTextUnmarshaler
		}
		sliceTarget := &TokenSliceTarget{}
		cSlice := config.NewConfigFor(map[string]any{
			"tokens": []any{
				map[string]any{"val": "blue"},
				"red",
			},
		})
		Expect(cSlice.InitConfig()).NotTo(HaveOccurred())
		Expect(cSlice.Unmarshal(sliceTarget)).NotTo(HaveOccurred())
		Expect(sliceTarget.tokens).To(Equal([]FailingTextUnmarshaler{{val: "blue"}, {val: "red"}}))

		type TokenMapPtrTarget struct {
			tokens map[string]*FailingTextUnmarshaler
		}
		mapTarget := &TokenMapPtrTarget{}
		cMap := config.NewConfigFor(map[string]any{
			"tokens": map[string]any{
				"object":     map[string]any{"val": "blue"},
				"text":       "red",
				"overridden": "blue",
				"empty":      nil,
			},
		})
		Expect(cMap.AddOverride("tokens.overridden", "green")).NotTo(HaveOccurred())
		Expect(cMap.InitConfig()).NotTo(HaveOccurred())
		Expect(cMap.Unmarshal(mapTarget)).NotTo(HaveOccurred())
		Expect(mapTarget.tokens["object"]).NotTo(BeNil())
		Expect(mapTarget.tokens["object"].val).To(Equal("blue"))
		Expect(mapTarget.tokens["text"]).NotTo(BeNil())
		Expect(mapTarget.tokens["text"].val).To(Equal("red"))
		Expect(mapTarget.tokens["overridden"]).NotTo(BeNil())
		Expect(mapTarget.tokens["overridden"].val).To(Equal("green"))
		Expect(mapTarget.tokens).To(HaveKey("empty"))
		Expect(mapTarget.tokens["empty"]).To(BeNil())

		badTokenMap := &TokenMapPtrTarget{}
		cBadToken := config.NewConfigFor(map[string]any{
			"tokens": map[string]any{"bad": "invalid"},
		})
		Expect(cBadToken.InitConfig()).NotTo(HaveOccurred())
		Expect(cBadToken.Unmarshal(badTokenMap)).To(HaveOccurred())
		Expect(badTokenMap.tokens).To(BeNil())
	})

	It("rejects duplicate converted map keys across scalar and composite maps", func() {
		type StructPortMap struct {
			items map[uint16]Book
		}
		structTarget := &StructPortMap{}
		cStruct := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"80":  lesmis,
				"080": germinal,
			},
		})
		Expect(cStruct.InitConfig()).NotTo(HaveOccurred())
		err := cStruct.Unmarshal(structTarget)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("duplicate map key"))
		Expect(structTarget.items).To(BeNil())

		type PtrPortMap struct {
			items map[uint16]*Book
		}
		ptrTarget := &PtrPortMap{}
		cPtr := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"80":  lesmis,
				"080": germinal,
			},
		})
		Expect(cPtr.InitConfig()).NotTo(HaveOccurred())
		err = cPtr.Unmarshal(ptrTarget)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("duplicate map key"))
		Expect(ptrTarget.items).To(BeNil())

		nilPtrTarget := &PtrPortMap{}
		cNilPtr := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"80":  nil,
				"080": nil,
			},
		})
		Expect(cNilPtr.InitConfig()).NotTo(HaveOccurred())
		err = cNilPtr.Unmarshal(nilPtrTarget)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("duplicate map key"))
		Expect(nilPtrTarget.items).To(BeNil())

		type TokenPtrPortMap struct {
			items map[uint16]*FailingTextUnmarshaler
		}
		tokenPtrTarget := &TokenPtrPortMap{}
		cTokenPtr := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"80":  "blue",
				"080": "red",
			},
		})
		Expect(cTokenPtr.InitConfig()).NotTo(HaveOccurred())
		err = cTokenPtr.Unmarshal(tokenPtrTarget)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("duplicate map key"))
		Expect(tokenPtrTarget.items).To(BeNil())

		type NestedPortMap struct {
			items map[uint16]map[string]string
		}
		nestedTarget := &NestedPortMap{}
		cNested := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"80":  map[string]any{"proto": "http"},
				"080": map[string]any{"proto": "alt"},
			},
		})
		Expect(cNested.InitConfig()).NotTo(HaveOccurred())
		err = cNested.Unmarshal(nestedTarget)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("duplicate map key"))
		Expect(nestedTarget.items).To(BeNil())

		type ScalarPortMap struct {
			items map[uint16]string
		}
		scalarTarget := &ScalarPortMap{}
		cScalar := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"80":  "http",
				"080": "alt",
			},
		})
		Expect(cScalar.InitConfig()).NotTo(HaveOccurred())
		err = cScalar.Unmarshal(scalarTarget)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("duplicate map key"))
		Expect(scalarTarget.items).To(BeNil())
	})

	It("applies overrides for bracketed literal keys and numeric map keys", func() {
		type OverrideMaps struct {
			structs  map[string]Book
			pointers map[string]*Book
			nested   map[string]map[string]string
			ports    map[uint16]string
		}
		target := &OverrideMaps{}
		c := config.NewConfigFor(map[string]any{
			"structs": map[string]any{
				"eu-west-1": lesmis,
			},
			"pointers": map[string]any{
				"eu-west-1": germinal,
			},
			"nested": map[string]any{
				"eu-west-1": map[string]any{"zone": "a"},
			},
			"ports": map[string]any{
				"80": "http",
			},
		})
		Expect(c.AddOverride("structs.[eu-west-1].author", "Override Struct")).NotTo(HaveOccurred())
		Expect(c.AddOverride("pointers.[eu-west-1].author", "Override Pointer")).NotTo(HaveOccurred())
		Expect(c.AddOverride("nested.[eu-west-1].zone", "b")).NotTo(HaveOccurred())
		Expect(c.AddOverride("ports.80", "web")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())

		Expect(target.structs["eu-west-1"].author).To(Equal("Override Struct"))
		Expect(target.pointers["eu-west-1"].author).To(Equal("Override Pointer"))
		Expect(target.nested["eu-west-1"]["zone"]).To(Equal("b"))
		Expect(target.ports[80]).To(Equal("web"))

		portVal, err := c.GetConfigValue("ports.80")
		Expect(err).NotTo(HaveOccurred())
		Expect(portVal).To(Equal("web"))
	})

	It("validates full configuration paths consistently across AddOverride, GetSubConfig, and GetConfigValue", func() {
		c := config.NewConfigFor(map[string]any{
			"port":        "80",
			"-port":       "90",
			"eu-west-1":   "ireland",
			"server.port": map[string]any{"host": "localhost"},
		})

		for _, invalid := range []string{"", ".", ".port", "port.", "a..b", "[]", "[port", "port]", "[a]b", "[a[b]]", "-port", `[a\`, `[a\]`, `[a\x]`, `[a\t]`, `[a\\\]`, `books[\[0\]]`} {
			addErr := c.AddOverride(invalid, "x")
			Expect(addErr).To(HaveOccurred(), invalid)
			Expect(addErr.Name()).To(Equal("InvalidPathError"), invalid)
			_, err := c.GetConfigValue(invalid)
			Expect(err).To(HaveOccurred(), invalid)
			Expect(err.Name()).To(Equal("InvalidPathError"), invalid)
			_, err = c.GetSubConfig(invalid)
			Expect(err).To(HaveOccurred(), invalid)
			Expect(err.Name()).To(Equal("InvalidPathError"), invalid)
		}

		// Valid path pointing to absent key still returns KeyNotFoundError with consistent key/components fields
		_, missingErr := c.GetConfigValue("[server.port].missing")
		Expect(missingErr).To(HaveOccurred())
		Expect(missingErr.Name()).To(Equal("KeyNotFoundError"))
		_, missingSubErr := c.GetSubConfig("[server.port].missing")
		Expect(missingSubErr).To(HaveOccurred())
		Expect(missingSubErr.Name()).To(Equal("KeyNotFoundError"))
		missingAttrs := core.UnprotectValue(reflect.ValueOf(missingErr).Elem().FieldByName("DefaultError").Elem().FieldByName("attributes")).Interface()
		missingSubAttrs := core.UnprotectValue(reflect.ValueOf(missingSubErr).Elem().FieldByName("DefaultError").Elem().FieldByName("attributes")).Interface()
		Expect(missingAttrs).To(Equal([]any{"key", "missing", "components", "[server.port].missing"}))
		Expect(missingAttrs).To(Equal(missingSubAttrs))

		Expect(c.AddOverride("[server.port].host", "127.0.0.1")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		v, err := c.GetConfigValue("port")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("80"))

		v, err = c.GetConfigValue("[-port]")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("90"))

		v, err = c.GetConfigValue("[eu-west-1]")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("ireland"))

		v, err = c.GetConfigValue("[server.port].host")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("127.0.0.1"))
	})

	It("supports escaped literal brackets and backslashes in bracketed path segments across all config operations", func() {
		c := config.NewConfig()
		Expect(c.LoadDefaultConfig(map[string]any{
			"a[b]": map[string]any{
				"host": "default-host",
				"port": 8080,
			},
		})).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfig(`[a\[b\]]`, "copied")).NotTo(HaveOccurred())
		Expect(c.LoadConfig(map[string]any{
			"regions": map[string]any{
				"east":   "plain-east",
				"[east]": "bracket-east",
			},
			"a[b]": map[string]any{
				"host": "base-host",
				"port": 9090,
			},
			"a]b":  "right-bracket",
			"a[b":  "left-bracket",
			`a\b`:  "backslash",
			`a\]b`: "backslash-right-bracket",
			"[":    "open-only",
			"]":    "close-only",
			`\`:    "slash-only",
			"a[0]": []any{"zero", "one"},
		})).NotTo(HaveOccurred())

		Expect(c.AddOverride(`regions.[\[east\]]`, "override-bracket-east")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[a\[b\]].host`, "override-host")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[a\]b]`, "override-right")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[a\[b]`, "override-left")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[a\\b]`, "override-slash")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[a\\\]b]`, "override-slash-right")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[\[]`, "override-open")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[\]]`, "override-close")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[\\]`, "override-slash-only")).NotTo(HaveOccurred())
		Expect(c.AddOverride(`[a\[0\]][1]`, "override-one")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		Expect(c.GetConfigValue("regions.east")).To(Equal("plain-east"))
		Expect(c.GetConfigValue(`regions.[\[east\]]`)).To(Equal("override-bracket-east"))
		Expect(c.GetConfigValue(`[a\[b\]].host`)).To(Equal("override-host"))
		Expect(c.GetConfigValue(`[a\[b\]].port`)).To(Equal("9090"))
		Expect(c.GetConfigValue("copied.host")).To(Equal("default-host"))
		Expect(c.GetConfigValue("copied.port")).To(Equal("8080"))
		Expect(c.GetConfigValue(`[a\]b]`)).To(Equal("override-right"))
		Expect(c.GetConfigValue(`[a\[b]`)).To(Equal("override-left"))
		Expect(c.GetConfigValue(`[a\\b]`)).To(Equal("override-slash"))
		Expect(c.GetConfigValue(`[a\\\]b]`)).To(Equal("override-slash-right"))
		Expect(c.GetConfigValue(`[\[]`)).To(Equal("override-open"))
		Expect(c.GetConfigValue(`[\]]`)).To(Equal("override-close"))
		Expect(c.GetConfigValue(`[\\]`)).To(Equal("override-slash-only"))
		Expect(c.GetConfigValue(`[a\[0\]][0]`)).To(Equal("zero"))
		Expect(c.GetConfigValue(`[a\[0\]][1]`)).To(Equal("override-one"))

		sub, err := c.GetMapSubConfig(`[a\[b\]]`)
		Expect(err).NotTo(HaveOccurred())
		Expect(sub.GetConfigValue("host")).To(Equal("override-host"))
		Expect(sub.GetConfigValue("port")).To(Equal("9090"))

		sliceSub, err := c.GetSubConfig(`[a\[0\]]`)
		Expect(err).NotTo(HaveOccurred())
		Expect(sliceSub.IsWrappedSlice()).To(BeTrue())
		Expect(sliceSub.GetConfigValue(`[a\[0\]][1]`)).To(Equal("override-one"))

		type RegionMap struct {
			regions map[string]string
		}
		target := &RegionMap{}
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.regions["east"]).To(Equal("plain-east"))
		Expect(target.regions["[east]"]).To(Equal("override-bracket-east"))

		// childMapSubConfig formats error components canonically when a mapped key contains brackets or raw non-UTF-8 bytes.
		type BracketedNested struct {
			Section struct {
				Host string
			} `config:"a[b]"`
		}
		cBadNested := config.NewConfigFor(map[string]any{
			"a[b]": []any{"not-a-map"},
		})
		Expect(cBadNested.InitConfig()).NotTo(HaveOccurred())
		nestedErr := cBadNested.UnmarshalExported(&BracketedNested{})
		Expect(nestedErr).To(HaveOccurred())
		Expect(nestedErr.Name()).To(Equal("InvalidTypeKeyError"))
		nestedAttrs := core.UnprotectValue(reflect.ValueOf(nestedErr).Elem().FieldByName("DefaultError").Elem().FieldByName("attributes")).Interface()
		Expect(nestedAttrs).To(Equal([]any{"key", "a[b]", "components", `[a\[b\]]`}))

		type NonUTF8Nested struct {
			Section struct {
				Host string
			} `config:"a\xff[b]"`
		}
		cBadRaw := config.NewConfigFor(map[string]any{
			"a\xff[b]": []any{"not-a-map"},
		})
		Expect(cBadRaw.InitConfig()).NotTo(HaveOccurred())
		rawErr := cBadRaw.UnmarshalExported(&NonUTF8Nested{})
		Expect(rawErr).To(HaveOccurred())
		Expect(rawErr.Name()).To(Equal("InvalidTypeKeyError"))
		rawAttrs := core.UnprotectValue(reflect.ValueOf(rawErr).Elem().FieldByName("DefaultError").Elem().FieldByName("attributes")).Interface()
		Expect(rawAttrs).To(Equal([]any{"key", "a\xff[b]", "components", "[a\xff\\[b\\]]"}))

		cRawLookup := config.NewConfigFor(map[string]any{
			"a\xff[b]": "raw-byte-val",
		})
		Expect(cRawLookup.InitConfig()).NotTo(HaveOccurred())
		Expect(cRawLookup.GetConfigValue("[a\xff\\[b\\]]")).To(Equal("raw-byte-val"))
	})

	It("preserves literal brackets in raw map keys and distinguishes leading-zero keys while canonicalizing [+1] slice indices", func() {
		type RawKeyMaps struct {
			regions map[string]string
			codes   map[string]string
		}
		target := &RawKeyMaps{}
		c := config.NewConfigFor(map[string]any{
			"regions": map[string]any{
				"east":   "a",
				"[east]": "b",
			},
			"codes": map[string]any{
				"01":   "leading-zero",
				"1":    "one",
				"+1":   "plus-one",
				"+01":  "plus-leading-zero",
				"+abc": "plus-alpha",
			},
		})
		Expect(c.AddOverride("regions.east", "override-a")).NotTo(HaveOccurred())
		Expect(c.AddOverride("codes.01", "override-01")).NotTo(HaveOccurred())
		Expect(c.AddOverride("codes.1", "override-1")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())

		Expect(target.regions["east"]).To(Equal("override-a"))
		Expect(target.regions["[east]"]).To(Equal("b"))
		Expect(target.codes["01"]).To(Equal("override-01"))
		Expect(target.codes["1"]).To(Equal("override-1"))
		Expect(target.codes["+1"]).To(Equal("plus-one"))
		Expect(target.codes["+01"]).To(Equal("plus-leading-zero"))
		Expect(target.codes["+abc"]).To(Equal("plus-alpha"))

		plusOneVal, err := c.GetConfigValue("codes.[+1]")
		Expect(err).NotTo(HaveOccurred())
		Expect(plusOneVal).To(Equal("plus-one"))

		cPlus := config.NewConfigFor(map[string]any{
			"codes": map[string]any{
				"1":  "one",
				"+1": "plus-one",
			},
		})
		Expect(cPlus.AddOverride("codes.[+1]", "override-plus-1")).NotTo(HaveOccurred())
		Expect(cPlus.InitConfig()).NotTo(HaveOccurred())
		v1, err := cPlus.GetConfigValue("codes.1")
		Expect(err).NotTo(HaveOccurred())
		Expect(v1).To(Equal("one"))
		vPlus1, err := cPlus.GetConfigValue("codes.[+1]")
		Expect(err).NotTo(HaveOccurred())
		Expect(vPlus1).To(Equal("override-plus-1"))

		elems := &BookElemsSlice{}
		cSlice := config.NewConfigFor(favoritesList)
		Expect(cSlice.AddOverride("favorites.books.[+1].released", "false")).NotTo(HaveOccurred())
		Expect(cSlice.AddOverride("favorites.books.[0].author", "V. Hugo")).NotTo(HaveOccurred())
		Expect(cSlice.InitConfig()).NotTo(HaveOccurred())

		released, err := cSlice.GetConfigValue("favorites.books.[+1].released")
		Expect(err).NotTo(HaveOccurred())
		Expect(released).To(Equal("false"))
		releasedCanonical, err := cSlice.GetConfigValue("favorites.books.1.released")
		Expect(err).NotTo(HaveOccurred())
		Expect(releasedCanonical).To(Equal("false"))
		author0, err := cSlice.GetConfigValue("favorites.books.[+0].author")
		Expect(err).NotTo(HaveOccurred())
		Expect(author0).To(Equal("V. Hugo"))

		sub, err := cSlice.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())
		Expect(sub.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books[0].author).To(Equal("V. Hugo"))
		Expect(elems.books[1].released).To(BeFalse())
	})

	It("applies exact indexed slice element overrides while preserving field-scoped overrides", func() {
		type TokenSliceTarget struct {
			tokens []FailingTextUnmarshaler
		}
		target := &TokenSliceTarget{}
		c := config.NewConfigFor(map[string]any{
			"tokens": []any{
				"blue",
				map[string]any{"val": "red"},
				map[string]any{"val": "purple"},
			},
		})
		Expect(c.AddOverride("tokens.[+0]", "green")).NotTo(HaveOccurred())
		Expect(c.AddOverride("tokens.[1].val", "yellow")).NotTo(HaveOccurred())
		Expect(c.AddOverride("tokens.[2]", "orange")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.tokens).To(Equal([]FailingTextUnmarshaler{
			{val: "green"},
			{val: "yellow"},
			{val: "orange"},
		}))

		badStructSlice := &BookElemsSlice{}
		cBadStruct := config.NewConfigFor(favoritesList)
		Expect(cBadStruct.AddOverride("favorites.books.[0]", "not-a-book")).NotTo(HaveOccurred())
		Expect(cBadStruct.InitConfig()).NotTo(HaveOccurred())
		subStruct, err := cBadStruct.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())
		Expect(subStruct.Unmarshal(badStructSlice)).To(HaveOccurred())

		badMapSlice := &BookElemsMap{}
		cBadMap := config.NewConfigFor(favoritesListElems)
		Expect(cBadMap.AddOverride("favorites.books.[0]", "not-a-map")).NotTo(HaveOccurred())
		Expect(cBadMap.InitConfig()).NotTo(HaveOccurred())
		subMap, err := cBadMap.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())
		Expect(subMap.Unmarshal(badMapSlice)).To(HaveOccurred())

		type TextMapSliceTarget struct {
			items []TextMap
		}
		textMapTarget := &TextMapSliceTarget{}
		cTextMap := config.NewConfigFor(map[string]any{
			"items": []any{
				map[string]any{"k": "orig"},
				"a=b",
				map[string]any{"x": "y"},
			},
		})
		Expect(cTextMap.AddOverride("items.[0]", "k=overridden")).NotTo(HaveOccurred())
		Expect(cTextMap.AddOverride("items.[2].x", "z")).NotTo(HaveOccurred())
		Expect(cTextMap.InitConfig()).NotTo(HaveOccurred())
		Expect(cTextMap.Unmarshal(textMapTarget)).NotTo(HaveOccurred())
		Expect(textMapTarget.items).To(Equal([]TextMap{
			{"k": "overridden"},
			{"a": "b"},
			{"x": "z"},
		}))

		type ValueTextMapSliceTarget struct {
			items []ValueTextMap
		}
		valMapTarget := &ValueTextMapSliceTarget{}
		cValMap := config.NewConfigFor(map[string]any{
			"items": []any{"k=v"},
		})
		Expect(cValMap.AddOverride("items.[0]", "a=b")).NotTo(HaveOccurred())
		Expect(cValMap.InitConfig()).NotTo(HaveOccurred())
		Expect(cValMap.Unmarshal(valMapTarget)).NotTo(HaveOccurred())
		Expect(valMapTarget.items).To(Equal([]ValueTextMap{{"a": "b"}}))
	})

	It("matches numeric slice index aliases like [01] and prioritizes canonical [1] deterministically", func() {
		// Numeric alias [01] matches slice position 1 in both GetConfigValue and Unmarshal
		elems := &BookElemsSlice{}
		cAlias := config.NewConfigFor(favoritesList)
		Expect(cAlias.AddOverride("favorites.books.[01].released", "false")).NotTo(HaveOccurred())
		Expect(cAlias.AddOverride("favorites.books.foo.released", "false")).NotTo(HaveOccurred())
		Expect(cAlias.AddOverride("favorites.books.[01]", "ignored-by-prefix")).NotTo(HaveOccurred())
		Expect(cAlias.AddOverride("other.key", "val")).NotTo(HaveOccurred())
		Expect(cAlias.InitConfig()).NotTo(HaveOccurred())

		released, err := cAlias.GetConfigValue("favorites.books.1.released")
		Expect(err).NotTo(HaveOccurred())
		Expect(released).To(Equal("false"))

		// Unmarshal with only [01].released (without whole-element override)
		cAliasUnmarshal := config.NewConfigFor(favoritesList)
		Expect(cAliasUnmarshal.AddOverride("favorites.books.[01].released", "false")).NotTo(HaveOccurred())
		Expect(cAliasUnmarshal.AddOverride("favorites.books.[-1].released", "false")).NotTo(HaveOccurred())
		Expect(cAliasUnmarshal.AddOverride("favorites.books.foo.released", "false")).NotTo(HaveOccurred())
		Expect(cAliasUnmarshal.AddOverride("favorites.other.key", "val")).NotTo(HaveOccurred())
		Expect(cAliasUnmarshal.InitConfig()).NotTo(HaveOccurred())
		subAlias, err := cAliasUnmarshal.GetSubConfig("favorites")
		Expect(err).NotTo(HaveOccurred())
		Expect(subAlias.Unmarshal(elems)).NotTo(HaveOccurred())
		Expect(elems.books[1].released).To(BeFalse())

		// Whole-element alias [01] matches slice position 1
		type TokenSliceTarget struct {
			tokens []FailingTextUnmarshaler
		}
		tokTarget := &TokenSliceTarget{}
		cTok := config.NewConfigFor(map[string]any{
			"tokens": []any{"blue", "red"},
		})
		Expect(cTok.AddOverride("other.key", "val")).NotTo(HaveOccurred())
		Expect(cTok.AddOverride("tokens.[01]", "yellow")).NotTo(HaveOccurred())
		Expect(cTok.InitConfig()).NotTo(HaveOccurred())
		Expect(cTok.Unmarshal(tokTarget)).NotTo(HaveOccurred())
		Expect(tokTarget.tokens).To(Equal([]FailingTextUnmarshaler{{val: "blue"}, {val: "yellow"}}))

		// Multiple non-canonical aliases resolve deterministically (lexicographically smallest "[+1]" < "[01]")
		for range 20 {
			cTie := config.NewConfigFor(favoritesList)
			Expect(cTie.AddOverride("favorites.books.[01].author", "Alias01")).NotTo(HaveOccurred())
			Expect(cTie.AddOverride("favorites.books.[+1].author", "AliasPlus1")).NotTo(HaveOccurred())
			Expect(cTie.InitConfig()).NotTo(HaveOccurred())

			author, err := cTie.GetConfigValue("favorites.books.1.author")
			Expect(err).NotTo(HaveOccurred())
			Expect(author).To(Equal("AliasPlus1"))

			tieElems := &BookElemsSlice{}
			subTie, err := cTie.GetSubConfig("favorites")
			Expect(err).NotTo(HaveOccurred())
			Expect(subTie.Unmarshal(tieElems)).NotTo(HaveOccurred())
			Expect(tieElems.books[1].author).To(Equal("AliasPlus1"))

			tokTieTarget := &TokenSliceTarget{}
			cTokTie := config.NewConfigFor(map[string]any{
				"tokens": []any{"blue", "red"},
			})
			Expect(cTokTie.AddOverride("tokens.[01]", "yellow")).NotTo(HaveOccurred())
			Expect(cTokTie.AddOverride("tokens.[+1]", "green")).NotTo(HaveOccurred())
			Expect(cTokTie.InitConfig()).NotTo(HaveOccurred())
			Expect(cTokTie.Unmarshal(tokTieTarget)).NotTo(HaveOccurred())
			Expect(tokTieTarget.tokens).To(Equal([]FailingTextUnmarshaler{{val: "blue"}, {val: "green"}}))
		}

		// Canonical [1] deterministically wins over both [+1] and [01] aliases
		for range 20 {
			cPrec := config.NewConfigFor(favoritesList)
			Expect(cPrec.AddOverride("favorites.books.[01].author", "Alias01")).NotTo(HaveOccurred())
			Expect(cPrec.AddOverride("favorites.books.[+1].author", "AliasPlus1")).NotTo(HaveOccurred())
			Expect(cPrec.AddOverride("favorites.books.[1].author", "Canonical")).NotTo(HaveOccurred())
			Expect(cPrec.InitConfig()).NotTo(HaveOccurred())

			author, err := cPrec.GetConfigValue("favorites.books.[+1].author")
			Expect(err).NotTo(HaveOccurred())
			Expect(author).To(Equal("Canonical"))

			precElems := &BookElemsSlice{}
			subPrec, err := cPrec.GetSubConfig("favorites")
			Expect(err).NotTo(HaveOccurred())
			Expect(subPrec.Unmarshal(precElems)).NotTo(HaveOccurred())
			Expect(precElems.books[1].author).To(Equal("Canonical"))

			tokPrecTarget := &TokenSliceTarget{}
			cTokPrec := config.NewConfigFor(map[string]any{
				"tokens": []any{"blue", "red"},
			})
			Expect(cTokPrec.AddOverride("tokens.[01]", "yellow")).NotTo(HaveOccurred())
			Expect(cTokPrec.AddOverride("tokens.[+1]", "green")).NotTo(HaveOccurred())
			Expect(cTokPrec.AddOverride("tokens.[1]", "purple")).NotTo(HaveOccurred())
			Expect(cTokPrec.InitConfig()).NotTo(HaveOccurred())
			Expect(cTokPrec.Unmarshal(tokPrecTarget)).NotTo(HaveOccurred())
			Expect(tokPrecTarget.tokens).To(Equal([]FailingTextUnmarshaler{{val: "blue"}, {val: "purple"}}))
		}
	})

	It("unifies nested slice override precedence across GetConfigValue, GetSubConfig, and recursive Unmarshal", func() {
		type NestedGroup struct {
			items []Book
			shelf map[string]Book
			tags  []string
		}
		type NestedRoot struct {
			groups []NestedGroup
		}
		newNestedConfig := func() *config.Config {
			return config.NewConfigFor(map[string]any{
				"groups": []any{
					map[string]any{
						"items": []any{
							map[string]any{"author": "G0I0", "pages": 10},
							map[string]any{"author": "G0I1", "pages": 20},
						},
						"shelf": map[string]any{
							"featured": map[string]any{"author": "G0F", "pages": 15},
						},
						"tags": []any{"g0t0", "g0t1"},
					},
					map[string]any{
						"items": []any{
							map[string]any{"author": "G1I0", "pages": 30},
							map[string]any{"author": "G1I1", "pages": 40},
						},
						"shelf": map[string]any{
							"featured": map[string]any{"author": "G1F", "pages": 35},
						},
						"tags": []any{"g1t0", "g1t1"},
					},
				},
			})
		}

		// Case 1: Outer canonical + inner alias beats outer alias + inner canonical,
		// and outer canonical + inner alias beats both-alias, across all traversal modes.
		for range 20 {
			c := newNestedConfig()
			Expect(c.AddOverride("groups.[01].items.[1].author", "InnerCanonical")).NotTo(HaveOccurred())
			Expect(c.AddOverride("groups.[01].items.[+1].author", "BothAlias")).NotTo(HaveOccurred())
			Expect(c.AddOverride("groups.[1].items.[+1].author", "OuterCanonical")).NotTo(HaveOccurred())
			Expect(c.AddOverride("groups.[01].tags.[1]", "TagInnerCanonical")).NotTo(HaveOccurred())
			Expect(c.AddOverride("groups.[1].tags.[+1]", "TagOuterCanonical")).NotTo(HaveOccurred())
			Expect(c.AddOverride("groups.[01].shelf.featured.author", "ShelfAlias")).NotTo(HaveOccurred())
			Expect(c.AddOverride("groups.[1].shelf.featured.author", "ShelfCanonical")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			// Complete GetConfigValue
			author, err := c.GetConfigValue("groups.1.items.1.author")
			Expect(err).NotTo(HaveOccurred())
			Expect(author).To(Equal("OuterCanonical"))

			// Complete GetSubConfig -> GetConfigValue & Unmarshal
			fullSub, err := c.GetSubConfig("groups.1.items.1")
			Expect(err).NotTo(HaveOccurred())
			fullSubAuthor, err := fullSub.GetConfigValue("author")
			Expect(err).NotTo(HaveOccurred())
			Expect(fullSubAuthor).To(Equal("OuterCanonical"))
			fullSubBook := &Book{}
			Expect(fullSub.Unmarshal(fullSubBook)).NotTo(HaveOccurred())
			Expect(fullSubBook.author).To(Equal("OuterCanonical"))

			// Staged GetSubConfig -> GetConfigValue
			stage1, err := c.GetSubConfig("groups.1")
			Expect(err).NotTo(HaveOccurred())
			stagedAuthor, err := stage1.GetConfigValue("items.1.author")
			Expect(err).NotTo(HaveOccurred())
			Expect(stagedAuthor).To(Equal("OuterCanonical"))

			// Staged GetSubConfig -> GetSubConfig -> GetConfigValue & Unmarshal
			stage2, err := stage1.GetSubConfig("items.1")
			Expect(err).NotTo(HaveOccurred())
			stage2Author, err := stage2.GetConfigValue("author")
			Expect(err).NotTo(HaveOccurred())
			Expect(stage2Author).To(Equal("OuterCanonical"))
			stage2Book := &Book{}
			Expect(stage2.Unmarshal(stage2Book)).NotTo(HaveOccurred())
			Expect(stage2Book.author).To(Equal("OuterCanonical"))

			// Recursive Unmarshal from root (covers struct slices, whole-element slices, and map prefix propagation)
			root := &NestedRoot{}
			Expect(c.Unmarshal(root)).NotTo(HaveOccurred())
			Expect(root.groups[1].items[1].author).To(Equal("OuterCanonical"))
			Expect(root.groups[1].tags[1]).To(Equal("TagOuterCanonical"))
			Expect(root.groups[1].shelf["featured"].author).To(Equal("ShelfCanonical"))

			// Also verify Unmarshal from staged GetSubConfig
			stage1Group := &NestedGroup{}
			Expect(stage1.Unmarshal(stage1Group)).NotTo(HaveOccurred())
			Expect(stage1Group.items[1].author).To(Equal("OuterCanonical"))
			Expect(stage1Group.tags[1]).To(Equal("TagOuterCanonical"))
			Expect(stage1Group.shelf["featured"].author).To(Equal("ShelfCanonical"))
		}

		// Case 2: Outer alias tie-breaking ("[+1]" < "[01]") takes precedence over inner alias ordering.
		for range 20 {
			c := newNestedConfig()
			Expect(c.AddOverride("groups.[01].items.[+1].author", "ZeroOuter")).NotTo(HaveOccurred())
			Expect(c.AddOverride("groups.[+1].items.[01].author", "PlusOuter")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			author, err := c.GetConfigValue("groups.1.items.1.author")
			Expect(err).NotTo(HaveOccurred())
			Expect(author).To(Equal("PlusOuter"))

			stage1, err := c.GetSubConfig("groups.1")
			Expect(err).NotTo(HaveOccurred())
			stagedAuthor, err := stage1.GetConfigValue("items.1.author")
			Expect(err).NotTo(HaveOccurred())
			Expect(stagedAuthor).To(Equal("PlusOuter"))

			root := &NestedRoot{}
			Expect(c.Unmarshal(root)).NotTo(HaveOccurred())
			Expect(root.groups[1].items[1].author).To(Equal("PlusOuter"))
		}

		// Case 3: Child-local overrides outrank inherited parent overrides regardless of alias spelling,
		// both across slice boundaries and across map boundaries where both have equal slice-rank length.
		for range 20 {
			c := newNestedConfig()
			Expect(c.AddOverride("groups.[01].items.[1].author", "Inherited")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			sub, err := c.GetSubConfig("groups.1")
			Expect(err).NotTo(HaveOccurred())
			Expect(sub.AddOverride("items.[+1].author", "Local")).NotTo(HaveOccurred())

			author, err := sub.GetConfigValue("items.1.author")
			Expect(err).NotTo(HaveOccurred())
			Expect(author).To(Equal("Local"))

			subGroup := &NestedGroup{}
			Expect(sub.Unmarshal(subGroup)).NotTo(HaveOccurred())
			Expect(subGroup.items[1].author).To(Equal("Local"))

			// Map boundary: inherited override has 0 prior slice ranks (same length as local),
			// yet child-local override must still beat ancestor override.
			cMap := config.NewConfigFor(map[string]any{
				"app": map[string]any{
					"items": []any{
						map[string]any{"author": "I0", "pages": 10},
						map[string]any{"author": "I1", "pages": 20},
					},
				},
			})
			Expect(cMap.AddOverride("app.items.[1].author", "ParentCanonical")).NotTo(HaveOccurred())
			Expect(cMap.InitConfig()).NotTo(HaveOccurred())

			subMap, err := cMap.GetSubConfig("app")
			Expect(err).NotTo(HaveOccurred())
			Expect(subMap.AddOverride("items.[+1].author", "ChildLocalAlias")).NotTo(HaveOccurred())

			mapAuthor, err := subMap.GetConfigValue("items.1.author")
			Expect(err).NotTo(HaveOccurred())
			Expect(mapAuthor).To(Equal("ChildLocalAlias"))

			subMapItem, err := subMap.GetSubConfig("items.1")
			Expect(err).NotTo(HaveOccurred())
			itemAuthor, err := subMapItem.GetConfigValue("author")
			Expect(err).NotTo(HaveOccurred())
			Expect(itemAuthor).To(Equal("ChildLocalAlias"))

			mapGroup := &NestedGroup{}
			Expect(subMap.Unmarshal(mapGroup)).NotTo(HaveOccurred())
			Expect(mapGroup.items[1].author).To(Equal("ChildLocalAlias"))
		}
	})

	It("validates source path syntax in CopyDefaultConfig and CopyDefaultConfigForProfile before InitConfig", func() {
		c := config.NewConfig()
		for _, invalid := range []string{"", "a..b", "[unclosed", "a."} {
			err := c.CopyDefaultConfig(invalid, "dest")
			Expect(err).To(HaveOccurred(), invalid)
			Expect(err.Name()).To(Equal("InvalidPathError"), invalid)

			profErr := c.CopyDefaultConfigForProfile(invalid, "dest", "dev")
			Expect(profErr).To(HaveOccurred(), invalid)
			Expect(profErr.Name()).To(Equal("InvalidPathError"), invalid)
		}

		// Valid paths can still be registered before defaults are loaded.
		Expect(c.CopyDefaultConfig("favorites.books", "copied.books")).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("favorites.books", "profile.books", "dev")).NotTo(HaveOccurred())
		Expect(c.LoadDefaultConfig(favorites)).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		author, err := c.GetConfigValue("copied.books.[Les Miserables].author")
		Expect(err).NotTo(HaveOccurred())
		Expect(author).To(Equal("Victor Hugo"))

		profAuthor, err := c.GetConfigValue("profile.books.[Les Miserables].author")
		Expect(err).NotTo(HaveOccurred())
		Expect(profAuthor).To(Equal("Victor Hugo"))
	})

	It("resolves final slice indices with bounds checks and alias precedence in GetConfigValue", func() {
		for range 20 {
			c := config.NewConfigFor(map[string]any{
				"items": []any{"first", "second"},
				"codes": map[string]any{
					"01": "zero-one",
					"1":  "one",
					"+1": "plus-one",
				},
				"scalar": "hello",
			})
			Expect(c.AddOverride("items.[00]", "zero0")).NotTo(HaveOccurred())
			Expect(c.AddOverride("items.[+0]", "plus0")).NotTo(HaveOccurred())
			Expect(c.AddOverride("items.[01]", "zero1")).NotTo(HaveOccurred())
			Expect(c.AddOverride("items.[+1]", "plus1")).NotTo(HaveOccurred())
			Expect(c.AddOverride("items.[1]", "canon1")).NotTo(HaveOccurred())
			Expect(c.AddOverride("codes.1", "override-one")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			v0, err := c.GetConfigValue("items.0")
			Expect(err).NotTo(HaveOccurred())
			Expect(v0).To(Equal("plus0"))

			v1, err := c.GetConfigValue("items.[01]")
			Expect(err).NotTo(HaveOccurred())
			Expect(v1).To(Equal("canon1"))

			// Numeric map keys stay literal and distinct
			c01, err := c.GetConfigValue("codes.01")
			Expect(err).NotTo(HaveOccurred())
			Expect(c01).To(Equal("zero-one"))
			c1, err := c.GetConfigValue("codes.1")
			Expect(err).NotTo(HaveOccurred())
			Expect(c1).To(Equal("override-one"))
			cPlus1, err := c.GetConfigValue("codes.[+1]")
			Expect(err).NotTo(HaveOccurred())
			Expect(cPlus1).To(Equal("plus-one"))

			// Bounds and type checks on final slice segment
			_, oobHigh := c.GetConfigValue("items.2")
			Expect(oobHigh).To(HaveOccurred())
			Expect(oobHigh.Name()).To(Equal("KeyNotFoundError"))

			_, oobNeg := c.GetConfigValue("items.[-1]")
			Expect(oobNeg).To(HaveOccurred())
			Expect(oobNeg.Name()).To(Equal("KeyNotFoundError"))

			_, oobOverflow := c.GetConfigValue("items.99999999999999999999999")
			Expect(oobOverflow).To(HaveOccurred())
			Expect(oobOverflow.Name()).To(Equal("KeyNotFoundError"))

			_, subOverflow := c.GetSubConfig("items.99999999999999999999999")
			Expect(subOverflow).To(HaveOccurred())
			Expect(subOverflow.Name()).To(Equal("KeyNotFoundError"))

			_, badIdx := c.GetConfigValue("items.notanint")
			Expect(badIdx).To(HaveOccurred())
			Expect(badIdx.Name()).To(Equal("InvalidTypeKeyError"))

			_, scalarChild := c.GetConfigValue("scalar.child")
			Expect(scalarChild).To(HaveOccurred())
			Expect(scalarChild.Name()).To(Equal("InvalidTypeKeyError"))
		}

		// Plain final slice lookup without overrides
		cPlain := config.NewConfigFor(map[string]any{
			"items": []any{"alpha", "beta"},
		})
		Expect(cPlain.InitConfig()).NotTo(HaveOccurred())
		v, err := cPlain.GetConfigValue("items.1")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("beta"))
	})

	It("prevents collisions between literal map keys and multi-segment override paths", func() {
		type CollisionTarget struct {
			entries map[string]string
			nested  map[string]map[string]string
		}
		target := &CollisionTarget{}
		c := config.NewConfigFor(map[string]any{
			"entries": map[string]any{
				"a-1].[b-1": "literal-entry",
			},
			"nested": map[string]any{
				"a-1": map[string]any{
					"b-1": "orig-nested",
				},
			},
		})
		Expect(c.AddOverride("entries.[a-1].[b-1]", "multi-segment-override")).NotTo(HaveOccurred())
		Expect(c.AddOverride("nested.[a-1].[b-1]", "updated-nested")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())

		Expect(target.entries["a-1].[b-1"]).To(Equal("literal-entry"))
		Expect(target.nested["a-1"]["b-1"]).To(Equal("updated-nested"))
	})

	It("initializes map targets for pointer-receiver TextUnmarshaler implementations", func() {
		type InPlaceMapSliceTarget struct {
			items []InPlacePointerTextMap
		}
		target := &InPlaceMapSliceTarget{}
		c := config.NewConfigFor(map[string]any{
			"items": []any{"k=v", "x=y"},
		})
		Expect(c.AddOverride("items.[1]", "a=b")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.items).To(Equal([]InPlacePointerTextMap{{"k": "v"}, {"a": "b"}}))

		// Invalid text returns an error rather than panicking
		cErr := config.NewConfigFor(map[string]any{
			"items": []any{"missing-equals"},
		})
		Expect(cErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cErr.Unmarshal(&InPlaceMapSliceTarget{})).To(HaveOccurred())
	})

	It("applies quoted overrides to non-ASCII scalar and sequence-backed byte-slice struct fields", func() {
		type UnicodeFields struct {
			région  string //nolint:asciicheck // Intentionally testing non-ASCII Go field names.
			données []byte //nolint:asciicheck // Intentionally testing non-ASCII Go field names.
		}
		target := &UnicodeFields{}
		c := config.NewConfigFor(map[string]any{
			"région":  "us",
			"données": []any{byte('x'), byte('y')},
		})
		Expect(c.AddOverride("[région]", "eu")).NotTo(HaveOccurred())
		Expect(c.AddOverride("[données]", "abc")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.région).To(Equal("eu"))
		Expect(target.données).To(Equal([]byte("abc")))
	})

	It("preserves slice overrides when GetSubConfig extracts a wrapped slice", func() {
		type ItemsTarget struct {
			items []string
		}

		// Top-level wrapped slice
		c := config.NewConfigFor(map[string]any{
			"items": []any{"a", "b"},
			"other": []any{"x"},
		})
		Expect(c.AddOverride("items.[0]", "overridden")).NotTo(HaveOccurred())
		Expect(c.AddOverride("other.[0]", "ignored")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		sub, err := c.GetSubConfig("items")
		Expect(err).NotTo(HaveOccurred())
		Expect(sub.IsWrappedSlice()).To(BeTrue())
		val, err := sub.GetConfigValue("items.0")
		Expect(err).NotTo(HaveOccurred())
		Expect(val).To(Equal("overridden"))

		_, mapErr := c.GetMapSubConfig("items")
		Expect(mapErr).To(HaveOccurred())
		Expect(mapErr.Name()).To(Equal("InvalidTypeKeyError"))

		_, invalidPathErr := c.GetMapSubConfig("a..b")
		Expect(invalidPathErr).To(HaveOccurred())
		Expect(invalidPathErr.Name()).To(Equal("InvalidPathError"))

		_, missingErr := c.GetMapSubConfig("missing")
		Expect(missingErr).To(HaveOccurred())
		Expect(missingErr.Name()).To(Equal("KeyNotFoundError"))

		target := &ItemsTarget{}
		Expect(sub.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.items).To(Equal([]string{"overridden", "b"}))

		// Nested wrapped slice under map section
		cNested := config.NewConfigFor(favoritesList)
		Expect(cNested.AddOverride("favorites.books.[01].author", "NestedOverride")).NotTo(HaveOccurred())
		Expect(cNested.InitConfig()).NotTo(HaveOccurred())

		booksSub, err := cNested.GetSubConfig("favorites.books")
		Expect(err).NotTo(HaveOccurred())
		author, err := booksSub.GetConfigValue("books.1.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(author).To(Equal("NestedOverride"))

		booksTarget := &BookElemsSlice{}
		Expect(booksSub.Unmarshal(booksTarget)).NotTo(HaveOccurred())
		Expect(booksTarget.books[1].author).To(Equal("NestedOverride"))

		// Nested wrapped slice inside an outer slice preserves outer-to-inner precedence
		cDeep := config.NewConfigFor(map[string]any{
			"groups": []any{
				map[string]any{"items": []any{"g0a", "g0b"}},
				map[string]any{"items": []any{"g1a", "g1b"}},
			},
		})
		Expect(cDeep.AddOverride("groups.[01].items.[1]", "InnerCanonical")).NotTo(HaveOccurred())
		Expect(cDeep.AddOverride("groups.[1].items.[+1]", "OuterCanonical")).NotTo(HaveOccurred())
		Expect(cDeep.InitConfig()).NotTo(HaveOccurred())

		deepSub, err := cDeep.GetSubConfig("groups.1.items")
		Expect(err).NotTo(HaveOccurred())
		deepVal, err := deepSub.GetConfigValue("items.1")
		Expect(err).NotTo(HaveOccurred())
		Expect(deepVal).To(Equal("OuterCanonical"))

		deepTarget := &ItemsTarget{}
		Expect(deepSub.Unmarshal(deepTarget)).NotTo(HaveOccurred())
		Expect(deepTarget.items).To(Equal([]string{"g1a", "OuterCanonical"}))

		// 2D slice extracted via non-canonical alias retains wrapper key while preserving canonical precedence
		for range 20 {
			cMatrix := config.NewConfigFor(map[string]any{
				"matrix": []any{[]any{"base"}},
			})
			Expect(cMatrix.AddOverride("matrix.[00].0", "alias-override")).NotTo(HaveOccurred())
			Expect(cMatrix.AddOverride("matrix.0.0", "canonical-override")).NotTo(HaveOccurred())
			Expect(cMatrix.InitConfig()).NotTo(HaveOccurred())

			matrixSub, err := cMatrix.GetSubConfig("matrix.[00]")
			Expect(err).NotTo(HaveOccurred())
			matrixVal, err := matrixSub.GetConfigValue("[00].0")
			Expect(err).NotTo(HaveOccurred())
			Expect(matrixVal).To(Equal("canonical-override"))
		}
	})

	It("applies overrides to explicitly null scalar and byte-slice fields while preserving null and absent semantics", func() {
		type NullableFields struct {
			host    string
			absent  string
			payload []byte
			raw     []byte
			port    int
		}
		target := &NullableFields{}
		c := config.NewConfigFor(map[string]any{
			"host":    nil,
			"port":    nil,
			"payload": nil,
			"raw":     nil,
		})
		Expect(c.AddOverride("host", "localhost")).NotTo(HaveOccurred())
		Expect(c.AddOverride("payload", "abc")).NotTo(HaveOccurred())
		Expect(c.AddOverride("absent", "ignored")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		hostVal, err := c.GetConfigValue("host")
		Expect(err).NotTo(HaveOccurred())
		Expect(hostVal).To(Equal("localhost"))

		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.host).To(Equal("localhost"))
		Expect(target.port).To(Equal(0))
		Expect(target.payload).To(Equal([]byte("abc")))
		Expect(target.raw).To(BeNil())
		Expect(target.absent).To(Equal(""))
	})

	It("validates safely on a zero-value Config without panicking", func() {
		zero := &config.Config{}
		Expect(config.Validate(zero, &Book{pages: 0})).To(HaveOccurred())
		Expect(config.Validate(zero, &Book{pages: 10})).NotTo(HaveOccurred())
	})

	Describe("rays.profiles.active and defaultConfigFS profile handling", func() {
		It("skips profile-suffixed files when loading from defaultConfigFS", func() {
			fsys := fstest.MapFS{
				"app.yaml": &fstest.MapFile{
					Data: []byte("app:\n  base: loaded\n"),
				},
				"app-dev.yaml": &fstest.MapFile{
					Data: []byte("app:\n  base: overridden-by-default-profile\n  onlyDev: should-not-load\n"),
				},
			}
			c := config.NewConfig()
			Expect(c.AddDefaultConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			baseVal, err := c.GetConfigValue("app.base")
			Expect(err).NotTo(HaveOccurred())
			Expect(baseVal).To(Equal("loaded"))

			_, err = c.GetConfigValue("app.onlyDev")
			Expect(err).To(HaveOccurred())
		})

		It("lets programmatic LoadDefaultConfig override AddDefaultConfigFS without clobbering across InitConfig", func() {
			fsys := fstest.MapFS{
				"logging.yaml": &fstest.MapFile{
					Data: []byte("rays:\n  logging:\n    level: INFO\n    handler: DEFAULT\n"),
				},
			}
			c := config.NewConfig()
			Expect(c.AddDefaultConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c.LoadDefaultConfigAt(map[string]any{"level": "DEBUG"}, "rays.logging")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			level, err := c.GetConfigValue("rays.logging.level")
			Expect(err).NotTo(HaveOccurred())
			Expect(level).To(Equal("DEBUG"))
			handler, err := c.GetConfigValue("rays.logging.handler")
			Expect(err).NotTo(HaveOccurred())
			Expect(handler).To(Equal("DEFAULT"))

			c.Clear()
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			level, err = c.GetConfigValue("rays.logging.level")
			Expect(err).NotTo(HaveOccurred())
			Expect(level).To(Equal("DEBUG"))
		})

		It("activates comma-separated profiles from rays.profiles.active in base configFS with trimming and deduplication", func() {
			fsys := fstest.MapFS{
				"application.yaml": &fstest.MapFile{
					Data: []byte("rays:\n  profiles:\n    active: \" dev , , local , dev \"\napp:\n  source: base\n  order: base\n"),
				},
				"application-dev.yaml": &fstest.MapFile{
					Data: []byte("app:\n  source: dev\n  order: dev\n  devOnly: yes\n"),
				},
				"application-local.yaml": &fstest.MapFile{
					Data: []byte("app:\n  order: local\n  localOnly: yes\n"),
				},
			}
			c := config.NewConfig()
			Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			Expect(c.ActiveProfiles()).To(Equal([]string{"dev", "local"}))

			sourceVal, err := c.GetConfigValue("app.source")
			Expect(err).NotTo(HaveOccurred())
			Expect(sourceVal).To(Equal("dev"))

			orderVal, err := c.GetConfigValue("app.order")
			Expect(err).NotTo(HaveOccurred())
			Expect(orderVal).To(Equal("local"))

			devOnly, err := c.GetConfigValue("app.devOnly")
			Expect(err).NotTo(HaveOccurred())
			Expect(devOnly).To(Equal("yes"))

			localOnly, err := c.GetConfigValue("app.localOnly")
			Expect(err).NotTo(HaveOccurred())
			Expect(localOnly).To(Equal("yes"))
		})

		It("falls back to rays.profiles.active when SetActiveProfiles is given an empty slice, and prioritizes non-empty SetActiveProfiles", func() {
			fsys := fstest.MapFS{
				"application.yaml": &fstest.MapFile{
					Data: []byte("rays:\n  profiles:\n    active: dev\napp:\n  env: base\n"),
				},
				"application-dev.yaml": &fstest.MapFile{
					Data: []byte("app:\n  env: dev\n"),
				},
				"application-prod.yaml": &fstest.MapFile{
					Data: []byte("app:\n  env: prod\n"),
				},
			}

			// Empty SetActiveProfiles allows rays.profiles.active fallback
			c := config.NewConfig()
			Expect(c.AddConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c.SetActiveProfiles([]string{})).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			Expect(c.ActiveProfiles()).To(Equal([]string{"dev"}))
			envVal, err := c.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("dev"))

			// Non-empty SetActiveProfiles takes precedence over rays.profiles.active and overrides
			c2 := config.NewConfig()
			Expect(c2.AddConfigFS(fsys)).NotTo(HaveOccurred())
			Expect(c2.AddOverride("rays.profiles.active", "dev")).NotTo(HaveOccurred())
			Expect(c2.SetActiveProfiles([]string{"prod"})).NotTo(HaveOccurred())
			Expect(c2.InitConfig()).NotTo(HaveOccurred())
			Expect(c2.ActiveProfiles()).To(Equal([]string{"prod"}))
			envVal, err = c2.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("prod"))
		})

		It("supports AddOverride for rays.profiles.active with or without a base YAML entry, including clearing via empty string", func() {
			fsysWithoutKey := fstest.MapFS{
				"application.yaml": &fstest.MapFile{
					Data: []byte("app:\n  env: base\n"),
				},
				"application-staging.yaml": &fstest.MapFile{
					Data: []byte("app:\n  env: staging\n"),
				},
			}
			c := config.NewConfig()
			Expect(c.AddConfigFS(fsysWithoutKey)).NotTo(HaveOccurred())
			Expect(c.AddOverride("rays.profiles.active", "staging")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			Expect(c.ActiveProfiles()).To(Equal([]string{"staging"}))
			envVal, err := c.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("staging"))

			// Override to empty string disables base rays.profiles.active
			cClear := config.NewConfig()
			Expect(cClear.LoadConfigAt(map[string]any{"active": "staging"}, "rays.profiles")).NotTo(HaveOccurred())
			Expect(cClear.LoadConfig(map[string]any{"app": map[string]any{"env": "base"}})).NotTo(HaveOccurred())
			Expect(cClear.LoadConfigForProfile(map[string]any{"app": map[string]any{"env": "staging"}}, "staging")).NotTo(HaveOccurred())
			Expect(cClear.AddOverride("rays.profiles.active", "")).NotTo(HaveOccurred())
			Expect(cClear.InitConfig()).NotTo(HaveOccurred())
			Expect(cClear.ActiveProfiles()).To(BeEmpty())
			envVal, err = cClear.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("base"))
		})

		It("strips rays.profiles.active in loadDefaultConfig and loadConfigForProfile without mutating caller maps", func() {
			defaultMap := map[string]any{
				"rays": map[string]any{
					"profiles": map[string]any{
						"active": "fromDefault",
					},
				},
			}
			defaultWithSiblings := map[string]any{
				"rays": map[string]any{
					"logging": map[string]any{"level": "INFO"},
					"profiles": map[string]any{
						"active": "fromDefaultSibling",
						"extra":  "kept",
					},
				},
			}
			nonMapRays := map[string]any{"rays": "scalar"}
			nonMapProfiles := map[string]any{"rays": map[string]any{"profiles": "scalar"}}
			noActiveKey := map[string]any{"rays": map[string]any{"profiles": map[string]any{"other": "val"}}}

			c := config.NewConfig()
			Expect(c.LoadDefaultConfig(defaultMap)).NotTo(HaveOccurred())
			Expect(c.LoadDefaultConfig(defaultWithSiblings)).NotTo(HaveOccurred())
			Expect(c.LoadDefaultConfigAt(map[string]any{"active": "fromDefaultAt"}, "rays.profiles")).NotTo(HaveOccurred())
			Expect(c.LoadDefaultConfig(noActiveKey)).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			cNonMap := config.NewConfig()
			Expect(cNonMap.LoadDefaultConfig(nonMapRays)).NotTo(HaveOccurred())
			Expect(cNonMap.LoadDefaultConfig(nonMapProfiles)).NotTo(HaveOccurred())
			Expect(cNonMap.InitConfig()).NotTo(HaveOccurred())
			profilesScalar, err := cNonMap.GetConfigValue("rays.profiles")
			Expect(err).NotTo(HaveOccurred())
			Expect(profilesScalar).To(Equal("scalar"))

			// Caller maps must remain unmutated
			Expect(defaultMap["rays"].(map[string]any)["profiles"].(map[string]any)["active"]).To(Equal("fromDefault"))
			Expect(defaultWithSiblings["rays"].(map[string]any)["profiles"].(map[string]any)["active"]).To(Equal("fromDefaultSibling"))

			// No profile activated and rays.profiles.active is absent
			Expect(c.ActiveProfiles()).To(BeEmpty())
			_, err = c.GetConfigValue("rays.profiles.active")
			Expect(err).To(HaveOccurred())
			otherVal, err := c.GetConfigValue("rays.profiles.other")
			Expect(err).NotTo(HaveOccurred())
			Expect(otherVal).To(Equal("val"))
			extraVal, err := c.GetConfigValue("rays.profiles.extra")
			Expect(err).NotTo(HaveOccurred())
			Expect(extraVal).To(Equal("kept"))

			// Profile config must also strip rays.profiles.active and cannot overwrite base value
			profileMap := map[string]any{
				"rays": map[string]any{
					"profiles": map[string]any{
						"active": "prod",
					},
				},
				"app": map[string]any{
					"env": "dev",
				},
			}
			c2 := config.NewConfig()
			Expect(c2.LoadConfig(map[string]any{
				"rays": map[string]any{
					"profiles": map[string]any{
						"active": "dev",
					},
				},
			})).NotTo(HaveOccurred())
			Expect(c2.LoadConfigForProfile(profileMap, "dev")).NotTo(HaveOccurred())
			Expect(c2.LoadConfigForProfileAt(map[string]any{"active": "prod"}, "dev", "rays.profiles")).NotTo(HaveOccurred())
			Expect(c2.InitConfig()).NotTo(HaveOccurred())

			Expect(profileMap["rays"].(map[string]any)["profiles"].(map[string]any)["active"]).To(Equal("prod"))
			Expect(c2.ActiveProfiles()).To(Equal([]string{"dev"}))
			activeVal, err := c2.GetConfigValue("rays.profiles.active")
			Expect(err).NotTo(HaveOccurred())
			Expect(activeVal).To(Equal("dev"))
			envVal, err := c2.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("dev"))

			// Profile-only rays.profiles.active without base entry leaves rays.profiles absent
			c3 := config.NewConfig()
			Expect(c3.LoadConfigForProfile(map[string]any{
				"rays": map[string]any{
					"profiles": map[string]any{
						"active": "prod",
					},
				},
			}, "dev")).NotTo(HaveOccurred())
			Expect(c3.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
			Expect(c3.InitConfig()).NotTo(HaveOccurred())
			_, err = c3.GetSubConfig("rays")
			Expect(err).To(HaveOccurred())
		})

		It("handles nil or non-string rays.profiles.active values cleanly", func() {
			cNil := config.NewConfigFor(map[string]any{
				"rays": map[string]any{
					"profiles": map[string]any{
						"active": nil,
					},
				},
			})
			Expect(cNil.InitConfig()).NotTo(HaveOccurred())
			Expect(cNil.ActiveProfiles()).To(BeEmpty())

			cSlice := config.NewConfigFor(map[string]any{
				"rays": map[string]any{
					"profiles": map[string]any{
						"active": []any{"dev"},
					},
				},
			})
			Expect(cSlice.InitConfig()).NotTo(HaveOccurred())
			Expect(cSlice.ActiveProfiles()).To(BeEmpty())
		})

		It("re-evaluates config-derived profiles across Clear and clears profileConfig on Reset", func() {
			c := config.NewConfig()
			Expect(c.LoadConfig(map[string]any{
				"rays": map[string]any{
					"profiles": map[string]any{
						"active": "dev",
					},
				},
				"app": map[string]any{"env": "base"},
			})).NotTo(HaveOccurred())
			Expect(c.LoadConfigForProfile(map[string]any{"app": map[string]any{"env": "dev"}}, "dev")).NotTo(HaveOccurred())
			Expect(c.LoadConfigForProfile(map[string]any{"app": map[string]any{"env": "prod"}}, "prod")).NotTo(HaveOccurred())

			Expect(c.InitConfig()).NotTo(HaveOccurred())
			Expect(c.ActiveProfiles()).To(Equal([]string{"dev"}))
			envVal, err := c.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("dev"))

			// Clear resets config-derived profiles so new overrides/base values take effect on re-init
			c.Clear()
			Expect(c.AddOverride("rays.profiles.active", "prod")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			Expect(c.ActiveProfiles()).To(Equal([]string{"prod"}))
			envVal, err = c.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("prod"))

			// Reset clears profileConfig as well
			c.Reset()
			Expect(c.SetActiveProfiles([]string{"prod"})).NotTo(HaveOccurred())
			Expect(c.LoadConfig(map[string]any{"app": map[string]any{"env": "base"}})).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())
			envVal, err = c.GetConfigValue("app.env")
			Expect(err).NotTo(HaveOccurred())
			Expect(envVal).To(Equal("base"))
		})
	})

	Describe("MessageSourceValidator integration", func() {
		It("returns localized ValidationError with unwrapped validator.ValidationErrors and translations", func() {
			c := config.NewConfigFor(map[string]any{"pages": 0})
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			err := c.Unmarshal(&Book{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("ValidationError"))
			Expect(err.Message()).To(Equal("pages must be greater than 0"))

			valErr, ok := errors.AsType[*config.ValidationError](err)
			Expect(ok).To(BeTrue())
			Expect(valErr.Translations()).To(HaveKeyWithValue("pages", "pages must be greater than 0"))

			rawErrs, ok := errors.AsType[validator.ValidationErrors](err)
			Expect(ok).To(BeTrue())
			Expect(rawErrs).To(HaveLen(1))
		})

		It("uses custom MessageSourceValidator via SetValidator and ignores nil", func() {
			frLocale := fr.New()
			holder := i18n.DefaultLocaleContextHolder{}.New(frLocale)
			ms := i18n.DefaultMessageSource{}.New(frLocale)
			ms.Validator().RegisterTagNameFunc(func(field reflect.StructField) string {
				if private, ok := field.Tag.Lookup("private"); ok {
					return private
				}
				return field.Name
			})
			Expect(ms.DefaultMessageBundle().LoadValidationTranslation(frtranslations.RegisterDefaultTranslations)).NotTo(HaveOccurred())
			Expect(ms.DefaultMessageBundle().AddTranslation("fields.book.pages", "Pages")).To(Succeed())
			customValidator := i18n.DefaultMessageSourceValidator{}.New(holder, ms)

			c := config.NewConfigFor(map[string]any{"pages": 0})
			origValidator := config.GetConfigValidator(c)
			c.SetValidator(nil)
			Expect(config.GetConfigValidator(c)).To(BeIdenticalTo(origValidator))

			c.SetValidator(customValidator)
			Expect(config.GetConfigValidator(c)).To(BeIdenticalTo(customValidator))
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			err := c.Unmarshal(&Book{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("ValidationError"))
			Expect(err.Message()).To(Equal("'Pages' doit être supérieur à 0"))
		})

		It("wraps non-ValidationErrors returned by MessageSourceValidator using NewErrorFrom", func() {
			c := config.NewConfigFor(map[string]any{"pages": 10})
			sentinel := errors.New("unexpected validator failure")
			c.SetValidator(failingMessageValidator{err: sentinel})
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			err := c.Unmarshal(&Book{})
			Expect(err).To(HaveOccurred())
			Expect(err.Name()).To(Equal("WrappedError"))
			Expect(errors.Is(err, sentinel)).To(BeTrue())
		})

		It("preserves distinct paths when multiple nested fields share the same leaf name", func() {
			type Endpoint struct {
				port int `validate:"gt=0"`
			}
			type AppEndpoints struct {
				db   Endpoint
				http Endpoint
			}

			c := config.NewConfigFor(map[string]any{
				"db":   map[string]any{"port": 0},
				"http": map[string]any{"port": 0},
			})
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			target := &AppEndpoints{}
			err := c.Unmarshal(target)
			Expect(err).To(HaveOccurred())
			Expect(target.db.port).To(Equal(0))
			Expect(target.http.port).To(Equal(0))
			Expect(err.Name()).To(Equal("ValidationError"))

			valErr, ok := errors.AsType[*config.ValidationError](err)
			Expect(ok).To(BeTrue())
			Expect(valErr.Translations()).To(HaveLen(2))
			Expect(valErr.Translations()).To(HaveKeyWithValue("db.port", "port must be greater than 0"))
			Expect(valErr.Translations()).To(HaveKeyWithValue("http.port", "port must be greater than 0"))
			Expect(err.Message()).To(Equal("port must be greater than 0; port must be greater than 0"))
		})

		It("accumulates colliding diagnostics that share the same field and namespace", func() {
			type TaggedConfig struct {
				tags map[string]string `validate:"dive,keys,min=2,endkeys,email"`
			}

			c := config.NewConfigFor(map[string]any{
				"tags": map[string]any{"a": "not-an-email"},
			})
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			target := &TaggedConfig{}
			err := c.Unmarshal(target)
			Expect(err).To(HaveOccurred())
			Expect(target.tags).To(HaveKeyWithValue("a", "not-an-email"))

			valErr, ok := errors.AsType[*config.ValidationError](err)
			Expect(ok).To(BeTrue())
			Expect(valErr.Translations()).To(HaveLen(1))
			Expect(valErr.Translations()["tags[a]"]).To(ContainSubstring("at least 2 characters"))
			Expect(valErr.Translations()["tags[a]"]).To(ContainSubstring("valid email address"))
			Expect(err.Message()).To(ContainSubstring("at least 2 characters"))
			Expect(err.Message()).To(ContainSubstring("valid email address"))
		})

		It("preserves DefaultMessageSource tag and lowercase field-name resolution when private tag is absent", func() {
			type UserPayload struct {
				Email string `json:"email" validate:"required"`
				Count int    `validate:"gte=1"`
			}

			c := config.NewConfig()
			v := config.GetConfigValidator(c)
			err := v.Validate(&UserPayload{Email: "", Count: 0})
			Expect(err).To(HaveOccurred())

			valErrs, ok := errors.AsType[validator.ValidationErrors](err)
			Expect(ok).To(BeTrue())
			translated := v.TranslateValidationErrors(valErrs)
			Expect(translated).To(HaveKeyWithValue("email", "email is a required field"))
			Expect(translated).To(HaveKeyWithValue("count", "count must be 1 or greater"))
		})

		It("routes non-string scalar conversions through TextUnmarshaler for string-kind types", func() {
			type CodeTarget struct {
				code strictStringCode
			}

			cValid := config.NewConfigFor(map[string]any{"code": 42})
			Expect(cValid.InitConfig()).NotTo(HaveOccurred())
			target := &CodeTarget{}
			Expect(cValid.Unmarshal(target)).NotTo(HaveOccurred())
			Expect(target.code).To(Equal(strictStringCode("42")))

			cInvalid := config.NewConfigFor(map[string]any{"code": 123})
			Expect(cInvalid.InitConfig()).NotTo(HaveOccurred())
			Expect(cInvalid.Unmarshal(&CodeTarget{})).To(HaveOccurred())
		})

		It("safely synchronizes concurrent SetValidator and GetSubConfig calls without deadlocking InitConfig", func() {
			c := config.NewConfigFor(map[string]any{
				"source": map[string]any{"pages": 10},
			})
			Expect(c.CopyDefaultConfig("source", "copied")).NotTo(HaveOccurred())
			Expect(c.InitConfig()).NotTo(HaveOccurred())

			v1 := config.GetConfigValidator(c)
			v2 := config.GetConfigValidator(config.NewConfig())

			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer GinkgoRecover()
				defer wg.Done()
				for range 50 {
					c.SetValidator(v2)
					c.SetValidator(v1)
				}
			}()
			go func() {
				defer GinkgoRecover()
				defer wg.Done()
				for range 50 {
					sub, err := c.GetSubConfig("source")
					Expect(err).NotTo(HaveOccurred())
					Expect(config.GetConfigValidator(sub)).NotTo(BeNil())
				}
			}()
			wg.Wait()
		})
	})
})
