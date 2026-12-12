package config_test

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/boot/config"
	"github.com/BeamFoundry/rays/internal/boot/logger"
	_ "github.com/BeamFoundry/rays/pkg/testing"
	. "github.com/BeamFoundry/rays/pkg/util"
)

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

type NonComparableKey struct {
	Part any
}

func (k *NonComparableKey) UnmarshalText(text []byte) error {
	k.Part = append([]byte(nil), text...)
	return nil
}

type MutatingPtrTextMap map[string]string

func (m *MutatingPtrTextMap) UnmarshalText(text []byte) error {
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

		for _, invalid := range []string{"", ".", ".port", "port.", "a..b", "[]", "[port", "port]", "[a]b", "[a[b]]", "-port"} {
			Expect(c.AddOverride(invalid, "x")).To(HaveOccurred(), invalid)
			_, err := c.GetConfigValue(invalid)
			Expect(err).To(HaveOccurred(), invalid)
			_, err = c.GetSubConfig(invalid)
			Expect(err).To(HaveOccurred(), invalid)
		}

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

	It("resolves multi-level slice override precedence consistently across GetConfigValue, staged GetSubConfig, and recursive Unmarshal", func() {
		type NestedGroup struct {
			items []Book
		}
		type NestedRoot struct {
			groups []NestedGroup
		}
		nestedData := map[string]any{
			"groups": []any{
				map[string]any{"items": []any{lesmis, germinal}},
				map[string]any{"items": []any{lesmis, germinal}},
			},
		}

		cases := []struct {
			name      string
			overrides map[string]string
			expected  string
		}{
			{
				name: "outer canonical beats outer alias even when inner is canonical on alias",
				overrides: map[string]string{
					"groups.[1].items.[+1].author": "OuterCanonical",
					"groups.[01].items.[1].author": "InnerCanonical",
				},
				expected: "OuterCanonical",
			},
			{
				name: "outer canonical beats outer alias with identical inner alias",
				overrides: map[string]string{
					"groups.[1].items.[+1].author":  "OuterCanonical",
					"groups.[01].items.[+1].author": "OuterAlias",
				},
				expected: "OuterCanonical",
			},
			{
				name: "same outer alias defers to inner canonical over inner alias",
				overrides: map[string]string{
					"groups.[+1].items.[1].author":  "InnerCanonical",
					"groups.[+1].items.[01].author": "InnerAlias",
				},
				expected: "InnerCanonical",
			},
			{
				name: "outer alias tie-breaker prefers lexicographically smaller token",
				overrides: map[string]string{
					"groups.[+1].items.[1].author": "OuterPlus",
					"groups.[01].items.[1].author": "OuterZero",
				},
				expected: "OuterPlus",
			},
		}

		for _, tc := range cases {
			for range 10 {
				c := config.NewConfigFor(nestedData)
				for k, v := range tc.overrides {
					Expect(c.AddOverride(k, v)).NotTo(HaveOccurred(), tc.name)
				}
				Expect(c.InitConfig()).NotTo(HaveOccurred(), tc.name)

				// 1. Complete GetConfigValue traversal
				directVal, err := c.GetConfigValue("groups.[1].items.[1].author")
				Expect(err).NotTo(HaveOccurred(), tc.name)
				Expect(directVal).To(Equal(tc.expected), tc.name)

				// 2. Staged GetSubConfig traversal
				stage1, err := c.GetSubConfig("groups.[1]")
				Expect(err).NotTo(HaveOccurred(), tc.name)
				stagedVal, err := stage1.GetConfigValue("items.[1].author")
				Expect(err).NotTo(HaveOccurred(), tc.name)
				Expect(stagedVal).To(Equal(tc.expected), tc.name)

				stage2, err := stage1.GetSubConfig("items.[1]")
				Expect(err).NotTo(HaveOccurred(), tc.name)
				stagedLeaf, err := stage2.GetConfigValue("author")
				Expect(err).NotTo(HaveOccurred(), tc.name)
				Expect(stagedLeaf).To(Equal(tc.expected), tc.name)

				// 3. Recursive Unmarshal traversal
				root := &NestedRoot{}
				Expect(c.Unmarshal(root)).NotTo(HaveOccurred(), tc.name)
				Expect(root.groups[1].items[1].author).To(Equal(tc.expected), tc.name)

				// 4. Staged GetSubConfig + Unmarshal
				group := &NestedGroup{}
				Expect(stage1.Unmarshal(group)).NotTo(HaveOccurred(), tc.name)
				Expect(group.items[1].author).To(Equal(tc.expected), tc.name)
			}
		}
	})

	It("validates safely on a zero-value Config without panicking", func() {
		zero := &config.Config{}
		Expect(config.Validate(zero, &Book{pages: 0})).To(HaveOccurred())
		Expect(config.Validate(zero, &Book{pages: 10})).NotTo(HaveOccurred())
	})

	It("supports non-ASCII map field names, struct-valued map slice elements, and direct TextUnmarshaler map fields", func() {
		uniType := reflect.StructOf([]reflect.StructField{
			{
				Name: "R\u00e9gions",
				Type: reflect.TypeFor[map[string]string](),
			},
		})
		uniTarget := reflect.New(uniType)
		cUni := config.NewConfigFor(map[string]any{
			"R\u00e9gions": map[string]any{
				"eu": "europe",
			},
		})
		Expect(cUni.AddOverride("[R\u00e9gions].eu", "eu-west")).NotTo(HaveOccurred())
		Expect(cUni.InitConfig()).NotTo(HaveOccurred())
		Expect(cUni.Unmarshal(uniTarget.Interface())).NotTo(HaveOccurred())
		uniMap, ok := uniTarget.Elem().Field(0).Interface().(map[string]string)
		Expect(ok).To(BeTrue())
		Expect(uniMap["eu"]).To(Equal("eu-west"))

		type SliceOfStructMaps struct {
			books []map[string]Book
		}
		sliceMapTarget := &SliceOfStructMaps{}
		cSliceMap := config.NewConfigFor(map[string]any{
			"books": []any{
				map[string]any{"germinal": germinal},
			},
		})
		Expect(cSliceMap.AddOverride("books.[0].germinal.author", "E. Zola")).NotTo(HaveOccurred())
		Expect(cSliceMap.InitConfig()).NotTo(HaveOccurred())
		Expect(cSliceMap.Unmarshal(sliceMapTarget)).NotTo(HaveOccurred())
		Expect(sliceMapTarget.books).To(HaveLen(1))
		Expect(sliceMapTarget.books[0]["germinal"].author).To(Equal("E. Zola"))

		type DirectTextMapTarget struct {
			fromText   TextMap
			fromObject TextMap
			overridden TextMap
			valueMap   ValueTextMap
		}
		directTarget := &DirectTextMapTarget{}
		cDirect := config.NewConfigFor(map[string]any{
			"fromText":   "a=b",
			"fromObject": map[string]any{"x": "y"},
			"overridden": map[string]any{"k": "orig"},
			"valueMap":   "v=1",
		})
		Expect(cDirect.AddOverride("overridden", "k=override")).NotTo(HaveOccurred())
		Expect(cDirect.InitConfig()).NotTo(HaveOccurred())
		Expect(cDirect.Unmarshal(directTarget)).NotTo(HaveOccurred())
		Expect(directTarget.fromText).To(Equal(TextMap{"a": "b"}))
		Expect(directTarget.fromObject).To(Equal(TextMap{"x": "y"}))
		Expect(directTarget.overridden).To(Equal(TextMap{"k": "override"}))
		Expect(directTarget.valueMap).To(Equal(ValueTextMap{"v": "1"}))
	})

	It("decodes text-decodable nested map values with exact overrides, text entries, and object entries", func() {
		type MapOfTextMaps struct {
			items map[string]TextMap
		}
		target := &MapOfTextMaps{}
		c := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"primary":  map[string]any{"k": "orig"},
				"fromText": "a=b",
				"fromObj":  map[string]any{"x": "y"},
			},
		})
		Expect(c.AddOverride("items.primary", "k=replacement")).NotTo(HaveOccurred())
		Expect(c.AddOverride("items.fromObj.x", "z")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.items["primary"]).To(Equal(TextMap{"k": "replacement"}))
		Expect(target.items["fromText"]).To(Equal(TextMap{"a": "b"}))
		Expect(target.items["fromObj"]).To(Equal(TextMap{"x": "z"}))

		type PortTextMap struct {
			items map[uint16]TextMap
		}
		badKeyTarget := &PortTextMap{}
		cBadKey := config.NewConfigFor(map[string]any{
			"items": map[string]any{"bad": "a=b"},
		})
		Expect(cBadKey.InitConfig()).NotTo(HaveOccurred())
		Expect(cBadKey.Unmarshal(badKeyTarget)).To(HaveOccurred())
		Expect(badKeyTarget.items).To(BeNil())

		badValTarget := &MapOfTextMaps{}
		cBadVal := config.NewConfigFor(map[string]any{
			"items": map[string]any{"primary": "no-equals"},
		})
		Expect(cBadVal.InitConfig()).NotTo(HaveOccurred())
		Expect(cBadVal.Unmarshal(badValTarget)).To(HaveOccurred())
		Expect(badValTarget.items).To(BeNil())

		dupTarget := &PortTextMap{}
		cDup := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"80":  "a=b",
				"080": "c=d",
			},
		})
		Expect(cDup.InitConfig()).NotTo(HaveOccurred())
		err := cDup.Unmarshal(dupTarget)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("duplicate map key"))
		Expect(dupTarget.items).To(BeNil())
	})

	It("resolves final slice indices in GetConfigValue and preserves overrides on wrapped-slice GetSubConfig", func() {
		c := config.NewConfigFor(map[string]any{
			"items": []any{"a", "b"},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		v0, err := c.GetConfigValue("items.[0]")
		Expect(err).NotTo(HaveOccurred())
		Expect(v0).To(Equal("a"))
		_, err = c.GetConfigValue("items.[2]")
		Expect(err).To(HaveOccurred())
		_, err = c.GetConfigValue("items.bad")
		Expect(err).To(HaveOccurred())

		cOver := config.NewConfigFor(map[string]any{
			"items": []any{"a"},
		})
		Expect(cOver.AddOverride("items.[+0]", "b")).NotTo(HaveOccurred())
		Expect(cOver.InitConfig()).NotTo(HaveOccurred())

		vOver, err := cOver.GetConfigValue("items.[0]")
		Expect(err).NotTo(HaveOccurred())
		Expect(vOver).To(Equal("b"))

		type ItemsSlice struct {
			items []string
		}
		rootTarget := &ItemsSlice{}
		Expect(cOver.Unmarshal(rootTarget)).NotTo(HaveOccurred())
		Expect(rootTarget.items).To(Equal([]string{"b"}))

		subSlice, err := cOver.GetSubConfig("items")
		Expect(err).NotTo(HaveOccurred())
		subTarget := &ItemsSlice{}
		Expect(subSlice.Unmarshal(subTarget)).NotTo(HaveOccurred())
		Expect(subTarget.items).To(Equal([]string{"b"}))

		cFavs := config.NewConfigFor(favoritesList)
		Expect(cFavs.AddOverride("favorites.books.[0].author", "V. Hugo")).NotTo(HaveOccurred())
		Expect(cFavs.InitConfig()).NotTo(HaveOccurred())
		_, err = cFavs.GetConfigValue("favorites.books.[0]")
		Expect(err).To(HaveOccurred())

		subBooks, err := cFavs.GetSubConfig("favorites.books")
		Expect(err).NotTo(HaveOccurred())
		booksTarget := &BookElemsSlice{}
		Expect(subBooks.Unmarshal(booksTarget)).NotTo(HaveOccurred())
		Expect(booksTarget.books[0].author).To(Equal("V. Hugo"))
	})

	It("validates underscore-prefixed and colliding struct fields without panicking", func() {
		type Settings struct {
			X_limit int
			_limit  int `validate:"gt=0"`
		}
		bad := &Settings{}
		cBad := config.NewConfigFor(map[string]any{"X_limit": 1, "_limit": 0})
		Expect(cBad.InitConfig()).NotTo(HaveOccurred())
		err := cBad.Unmarshal(bad)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("_limit"))

		good := &Settings{}
		cGood := config.NewConfigFor(map[string]any{"X_limit": 1, "_limit": 5})
		Expect(cGood.InitConfig()).NotTo(HaveOccurred())
		Expect(cGood.Unmarshal(good)).NotTo(HaveOccurred())
		Expect(good.X_limit).To(Equal(1))
		Expect(good._limit).To(Equal(5))
	})

	It("supports bracketed literal paths in Load*At and leaves nil []byte fields unset", func() {
		c := config.NewConfig()
		Expect(c.LoadConfigAt(map[string]any{"host": "localhost"}, "[server.port]")).NotTo(HaveOccurred())
		Expect(c.LoadConfigAt(map[string]any{"host": "x"}, "")).To(HaveOccurred())
		Expect(c.LoadDefaultConfigAt(map[string]any{"host": "x"}, "")).To(HaveOccurred())
		Expect(c.LoadConfigForProfileAt(map[string]any{"host": "x"}, "dev", "")).To(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		host, err := c.GetConfigValue("[server.port].host")
		Expect(err).NotTo(HaveOccurred())
		Expect(host).To(Equal("localhost"))

		type NilBytes struct {
			payload []byte
		}
		nilTarget := &NilBytes{}
		cNil := config.NewConfigFor(map[string]any{"payload": nil})
		Expect(cNil.InitConfig()).NotTo(HaveOccurred())
		Expect(cNil.Unmarshal(nilTarget)).NotTo(HaveOccurred())
		Expect(nilTarget.payload).To(BeNil())
	})

	It("resolves mixed-scope slice override precedence independently of registration order", func() {
		type NestedGroup struct {
			items []Book
		}
		nestedData := map[string]any{
			"groups": []any{
				map[string]any{"items": []any{lesmis, germinal}},
				map[string]any{"items": []any{lesmis, germinal}},
			},
		}

		// Test both registration orders of the mixed-scope cycle scenario
		orders := [][]struct {
			k string
			v string
		}{
			{
				{"groups.[01].items.[+1].author", "InheritedReplaced"},
				{"groups.[1].items.[01].author", "OuterCanonical"},
				{"groups.[01].items.[1].author", "InnerCanonical"},
			},
			{
				{"groups.[1].items.[01].author", "OuterCanonical"},
				{"groups.[01].items.[1].author", "InnerCanonical"},
				{"groups.[01].items.[+1].author", "InheritedReplaced"},
			},
		}

		for _, order := range orders {
			parent := config.NewConfigFor(nestedData)
			for _, ov := range order {
				Expect(parent.AddOverride(ov.k, ov.v)).NotTo(HaveOccurred())
			}
			Expect(parent.InitConfig()).NotTo(HaveOccurred())

			child, err := parent.GetSubConfig("groups.[1]")
			Expect(err).NotTo(HaveOccurred())
			Expect(child.AddOverride("items.[+1].author", "LocalOverride")).NotTo(HaveOccurred())

			// Closer-scoped local override wins deterministically in both registration orders
			author, err := child.GetConfigValue("items.[1].author")
			Expect(err).NotTo(HaveOccurred())
			Expect(author).To(Equal("LocalOverride"))

			group := &NestedGroup{}
			Expect(child.Unmarshal(group)).NotTo(HaveOccurred())
			Expect(group.items[1].author).To(Equal("LocalOverride"))

			// Canonical local override beats local alias override at the same scope
			Expect(child.AddOverride("items.[1].author", "LocalCanonical")).NotTo(HaveOccurred())
			author2, err := child.GetConfigValue("items.[1].author")
			Expect(err).NotTo(HaveOccurred())
			Expect(author2).To(Equal("LocalCanonical"))

			group2 := &NestedGroup{}
			Expect(child.Unmarshal(group2)).NotTo(HaveOccurred())
			Expect(group2.items[1].author).To(Equal("LocalCanonical"))
		}
	})

	It("resolves nested slice-of-slices and rejects scalar intermediate paths in GetConfigValue", func() {
		c := config.NewConfigFor(map[string]any{
			"matrix": []any{
				[]any{"a", "b"},
				[]any{"c", "d"},
			},
			"items": []any{"scalar"},
		})
		Expect(c.AddOverride("matrix.[+0].[01]", "z")).NotTo(HaveOccurred())
		Expect(c.AddOverride("matrix.[+0].[01]", "z2")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		v, err := c.GetConfigValue("matrix.[0].[1]")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("z2"))

		v2, err := c.GetConfigValue("matrix.[1].[0]")
		Expect(err).NotTo(HaveOccurred())
		Expect(v2).To(Equal("c"))

		_, err = c.GetConfigValue("items.[0].sub")
		Expect(err).To(HaveOccurred())

		cBook := config.NewConfigFor(favorite)
		Expect(cBook.InitConfig()).NotTo(HaveOccurred())
		_, err = cBook.GetConfigValue("favorite.book.title.sub")
		Expect(err).To(HaveOccurred())
	})

	It("validates destination paths in CopyDefaultConfig and CopyDefaultConfigForProfile before InitConfig", func() {
		c := config.NewConfig()
		Expect(c.LoadDefaultConfig(favorites)).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfig("favorites.books", "regions.us east")).To(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("favorites.books", "regions.us east", "test")).To(HaveOccurred())
		Expect(c.CopyDefaultConfig("favorites.books", "regions.[us east]")).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("favorites.books", "profile.[us east]", "test")).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"test"})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		author, err := c.GetConfigValue("regions.[us east].Germinal.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(author).To(Equal("Emile Zola"))

		profileAuthor, err := c.GetConfigValue("profile.[us east].Germinal.author")
		Expect(err).NotTo(HaveOccurred())
		Expect(profileAuthor).To(Equal("Emile Zola"))
	})

	It("skips nil entries in text-decodable nested maps and prevents multi-segment override collisions with literal keys", func() {
		type MapOfTextMaps struct {
			items map[string]TextMap
		}
		target := &MapOfTextMaps{}
		c := config.NewConfigFor(map[string]any{
			"items": map[string]any{
				"empty":       nil,
				"overrideNil": nil,
				"a-1].[b-2":   "k=literal",
				"1].[2":       "k=literal-num",
			},
		})
		Expect(c.AddOverride("items.overrideNil", "a=b")).NotTo(HaveOccurred())
		Expect(c.AddOverride("items.[a-1].[b-2]", "k=nested-collision")).NotTo(HaveOccurred())
		Expect(c.AddOverride("items.1.2", "k=nested-num-collision")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())

		Expect(target.items).NotTo(HaveKey("empty"))
		Expect(target.items["overrideNil"]).To(Equal(TextMap{"a": "b"}))
		Expect(target.items["a-1].[b-2"]).To(Equal(TextMap{"k": "literal"}))
		Expect(target.items["1].[2"]).To(Equal(TextMap{"k": "literal-num"}))
	})

	It("reserves exported field names before private fields so cross-field validation stays bound to exported fields", func() {
		type RangeSettings struct {
			_limit  int `validate:"gt=0"`
			X_limit int `validate:"gt=0"`
			Max     int `validate:"gtefield=X_limit"`
		}

		// Max (10) >= X_limit (5) must pass even when _limit (100) is declared first
		valid := &RangeSettings{}
		cValid := config.NewConfigFor(map[string]any{
			"_limit":  100,
			"X_limit": 5,
			"Max":     10,
		})
		Expect(cValid.InitConfig()).NotTo(HaveOccurred())
		Expect(cValid.Unmarshal(valid)).NotTo(HaveOccurred())
		Expect(valid._limit).To(Equal(100))

		// Max (10) < X_limit (50) must fail even when _limit (1) is smaller than Max
		invalid := &RangeSettings{}
		cInvalid := config.NewConfigFor(map[string]any{
			"_limit":  1,
			"X_limit": 50,
			"Max":     10,
		})
		Expect(cInvalid.InitConfig()).NotTo(HaveOccurred())
		Expect(cInvalid.Unmarshal(invalid)).To(HaveOccurred())
	})

	It("enforces source shapes for map, slice, struct, and pointer-to-struct fields", func() {
		// Slice source must not decode as a map field, and absent map field stays nil
		type MapField struct {
			items   map[string]any
			missing map[string]any
		}
		mfSlice := &MapField{}
		cSlice := config.NewConfigFor(map[string]any{"items": []any{"x"}})
		Expect(cSlice.InitConfig()).NotTo(HaveOccurred())
		Expect(cSlice.Unmarshal(mfSlice)).NotTo(HaveOccurred())
		Expect(mfSlice.items).To(BeNil())
		Expect(mfSlice.missing).To(BeNil())

		// Genuine object containing inner "items" key still decodes normally
		mfObj := &MapField{}
		cObj := config.NewConfigFor(map[string]any{"items": map[string]any{"items": []any{"x"}}})
		Expect(cObj.InitConfig()).NotTo(HaveOccurred())
		Expect(cObj.Unmarshal(mfObj)).NotTo(HaveOccurred())
		Expect(mfObj.items).To(HaveKeyWithValue("items", []any{"x"}))

		// Object source containing inner "items" slice must not decode as a slice field
		type SliceField struct {
			items []string
		}
		sfObj := &SliceField{}
		Expect(cObj.Unmarshal(sfObj)).NotTo(HaveOccurred())
		Expect(sfObj.items).To(BeNil())

		// Slice source must be rejected for pointer-to-struct and ignored for value struct
		type ServerCfg struct {
			Server []string
		}
		type PtrHolder struct {
			Server *ServerCfg
		}
		type ValHolder struct {
			Server ServerCfg
		}
		cServerSlice := config.NewConfigFor(map[string]any{"Server": []any{"x"}})
		Expect(cServerSlice.InitConfig()).NotTo(HaveOccurred())
		ptrTarget := &PtrHolder{}
		Expect(cServerSlice.Unmarshal(ptrTarget)).To(HaveOccurred())
		Expect(ptrTarget.Server).To(BeNil())

		valTarget := &ValHolder{}
		Expect(cServerSlice.Unmarshal(valTarget)).NotTo(HaveOccurred())
		Expect(valTarget.Server.Server).To(BeNil())

		cServerObj := config.NewConfigFor(map[string]any{"Server": map[string]any{"Server": []any{"x"}}})
		Expect(cServerObj.InitConfig()).NotTo(HaveOccurred())
		ptrGood := &PtrHolder{}
		Expect(cServerObj.Unmarshal(ptrGood)).NotTo(HaveOccurred())
		Expect(ptrGood.Server).NotTo(BeNil())
		Expect(ptrGood.Server.Server).To(Equal([]string{"x"}))
	})

	It("rejects non-reflexive converted map keys such as NaN", func() {
		type FloatMap struct {
			weights map[float64]string
		}
		cNaN := config.NewConfigFor(map[string]any{
			"weights": map[string]any{
				"NaN": "first",
				"nan": "second",
			},
		})
		Expect(cNaN.InitConfig()).NotTo(HaveOccurred())
		nanTarget := &FloatMap{}
		Expect(cNaN.Unmarshal(nanTarget)).To(HaveOccurred())
		Expect(nanTarget.weights).To(BeNil())

		cOk := config.NewConfigFor(map[string]any{
			"weights": map[string]any{"3.5": "ok"},
		})
		Expect(cOk.InitConfig()).NotTo(HaveOccurred())
		okTarget := &FloatMap{}
		Expect(cOk.Unmarshal(okTarget)).NotTo(HaveOccurred())
		Expect(okTarget.weights[3.5]).To(Equal("ok"))
	})

	It("decodes text-decodable slice types like net.IP, preserves exact wrapped-slice overrides, and applies overrides to explicit nulls", func() {
		type NetCfg struct {
			ip  net.IP
			seq net.IP
		}
		netTarget := &NetCfg{}
		cNet := config.NewConfigFor(map[string]any{
			"ip":  "192.0.2.1",
			"seq": []any{192, 0, 2, 2},
		})
		Expect(cNet.InitConfig()).NotTo(HaveOccurred())
		Expect(cNet.Unmarshal(netTarget)).NotTo(HaveOccurred())
		Expect(netTarget.ip).To(Equal(net.ParseIP("192.0.2.1")))
		Expect(netTarget.seq).To(Equal(net.IP{192, 0, 2, 2}))

		// Wrapped slice subconfig preserves exact override on retained key
		type ByteHolder struct {
			payload []byte
		}
		cPayload := config.NewConfigFor(map[string]any{"payload": []any{65}})
		Expect(cPayload.AddOverride("payload", "xyz")).NotTo(HaveOccurred())
		Expect(cPayload.InitConfig()).NotTo(HaveOccurred())

		rootBytes := &ByteHolder{}
		Expect(cPayload.Unmarshal(rootBytes)).NotTo(HaveOccurred())
		Expect(rootBytes.payload).To(Equal([]byte("xyz")))

		subPayload, err := cPayload.GetSubConfig("payload")
		Expect(err).NotTo(HaveOccurred())
		subBytes := &ByteHolder{}
		Expect(subPayload.Unmarshal(subBytes)).NotTo(HaveOccurred())
		Expect(subBytes.payload).To(Equal([]byte("xyz")))

		// Map subconfig discards exact match on the map key itself, and missing multi-segment root returns error
		cMapExact := config.NewConfigFor(favorite)
		Expect(cMapExact.AddOverride("favorite.book", "ignored-on-map")).NotTo(HaveOccurred())
		Expect(cMapExact.AddOverride("other.key", "unrelated")).NotTo(HaveOccurred())
		Expect(cMapExact.InitConfig()).NotTo(HaveOccurred())
		_, err = cMapExact.GetConfigValue("missing.book.author")
		Expect(err).To(HaveOccurred())
		subBook, err := cMapExact.GetSubConfig("favorite.book")
		Expect(err).NotTo(HaveOccurred())
		bookTarget := &Book{}
		Expect(subBook.Unmarshal(bookTarget)).NotTo(HaveOccurred())
		Expect(bookTarget.author).To(Equal("Victor Hugo"))

		// Explicit null fields accept registered overrides while absent or unoverridden nulls stay unset
		type NullOverrideTarget struct {
			author  string
			kept    string
			payload []byte
		}
		nullTarget := &NullOverrideTarget{kept: "initial"}
		cNull := config.NewConfigFor(map[string]any{
			"payload": nil,
			"author":  nil,
			"kept":    nil,
		})
		Expect(cNull.AddOverride("payload", "xyz")).NotTo(HaveOccurred())
		Expect(cNull.AddOverride("author", "Victor")).NotTo(HaveOccurred())
		Expect(cNull.InitConfig()).NotTo(HaveOccurred())

		pv, err := cNull.GetConfigValue("payload")
		Expect(err).NotTo(HaveOccurred())
		Expect(pv).To(Equal("xyz"))
		_, err = cNull.GetConfigValue("kept")
		Expect(err).To(HaveOccurred())

		Expect(cNull.Unmarshal(nullTarget)).NotTo(HaveOccurred())
		Expect(nullTarget.payload).To(Equal([]byte("xyz")))
		Expect(nullTarget.author).To(Equal("Victor"))
		Expect(nullTarget.kept).To(Equal("initial"))
	})

	It("applies inner index overrides when decoding nested slices and validates incompatible nested overrides", func() {
		type MatrixAny struct {
			matrix [][]any
		}
		type MatrixInt struct {
			matrix [][]int
		}
		cMat := config.NewConfigFor(map[string]any{
			"matrix": []any{
				[]any{"a", "b"},
				"not-a-slice",
			},
		})
		Expect(cMat.AddOverride("matrix.[0].[1]", "z")).NotTo(HaveOccurred())
		Expect(cMat.InitConfig()).NotTo(HaveOccurred())

		matAny := &MatrixAny{}
		Expect(cMat.Unmarshal(matAny)).NotTo(HaveOccurred())
		Expect(matAny.matrix).To(Equal([][]any{{"a", "z"}}))

		// Inner conversion error propagates
		cMatErr := config.NewConfigFor(map[string]any{
			"matrix": []any{[]any{"1", "bad-int"}},
		})
		Expect(cMatErr.InitConfig()).NotTo(HaveOccurred())
		matInt := &MatrixInt{}
		Expect(cMatErr.Unmarshal(matInt)).To(HaveOccurred())
		Expect(matInt.matrix).To(BeNil())

		// Whole-element string override on non-text-decodable nested slice returns error
		cMatOverErr := config.NewConfigFor(map[string]any{
			"matrix": []any{[]any{"1"}},
		})
		Expect(cMatOverErr.AddOverride("matrix.[0]", "not-a-slice")).NotTo(HaveOccurred())
		Expect(cMatOverErr.InitConfig()).NotTo(HaveOccurred())
		matInt2 := &MatrixInt{}
		Expect(cMatOverErr.Unmarshal(matInt2)).To(HaveOccurred())
		Expect(matInt2.matrix).To(BeNil())

		// Nested text-decodable slice supports both string and sequence elements
		type ByteMatrix struct {
			rows [][]byte
		}
		cByteMat := config.NewConfigFor(map[string]any{
			"rows": []any{
				"abc",
				[]any{65, 66},
			},
		})
		Expect(cByteMat.AddOverride("rows.[1].[1]", "67")).NotTo(HaveOccurred())
		Expect(cByteMat.InitConfig()).NotTo(HaveOccurred())
		byteMat := &ByteMatrix{}
		Expect(cByteMat.Unmarshal(byteMat)).NotTo(HaveOccurred())
		Expect(byteMat.rows).To(Equal([][]byte{[]byte("abc"), {65, 67}}))

		// Assignable typed rows (e.g. []string in [][]string) are preserved alongside []any rows, while unrelated shapes are skipped
		type MatrixStr struct {
			matrix [][]string
		}
		cMatStr := config.NewConfigFor(map[string]any{
			"matrix": []any{
				[]string{"a", "b"},
				[]any{"c", "d"},
				"not-a-slice",
			},
		})
		Expect(cMatStr.AddOverride("matrix.[1].[1]", "z")).NotTo(HaveOccurred())
		Expect(cMatStr.InitConfig()).NotTo(HaveOccurred())
		matStr := &MatrixStr{}
		Expect(cMatStr.Unmarshal(matStr)).NotTo(HaveOccurred())
		Expect(matStr.matrix).To(Equal([][]string{{"a", "b"}, {"c", "z"}}))
	})

	It("validates from-path syntax on CopyDefaultConfig registration while deferring source lookup to InitConfig", func() {
		c := config.NewConfig()
		Expect(c.CopyDefaultConfig("", "dst.book")).To(HaveOccurred())
		Expect(c.CopyDefaultConfig("regions.us east", "dst.book")).To(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("", "dst.book", "dev")).To(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("regions.us east", "dst.book", "dev")).To(HaveOccurred())

		// Valid from path can be registered before defaults are loaded
		Expect(c.CopyDefaultConfig("regions.[us east]", "copied.region")).NotTo(HaveOccurred())
		Expect(c.CopyDefaultConfigForProfile("regions.[us east]", "copied.devRegion", "dev")).NotTo(HaveOccurred())
		Expect(c.SetActiveProfiles([]string{"dev"})).NotTo(HaveOccurred())
		Expect(c.LoadDefaultConfig(map[string]any{
			"regions": map[string]any{
				"us east": map[string]any{"host": "east.internal"},
			},
		})).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		v, err := c.GetConfigValue("copied.region.host")
		Expect(err).NotTo(HaveOccurred())
		Expect(v).To(Equal("east.internal"))

		vDev, err := c.GetConfigValue("copied.devRegion.host")
		Expect(err).NotTo(HaveOccurred())
		Expect(vDev).To(Equal("east.internal"))
	})

	It("ranks child-local overrides above inherited overrides across map boundaries and probes map overrides directly", func() {
		type ItemsHolder struct {
			items []Book
		}

		// Parent registers canonical slice override under a map boundary, child registers local alias
		parent := config.NewConfigFor(map[string]any{
			"groups": map[string]any{
				"east": map[string]any{
					"label": "orig",
					"items": []any{
						map[string]any{"author": "Base", "title": "T", "pages": 10},
					},
				},
			},
		})
		Expect(parent.AddOverride("groups.east.items.[0].author", "InheritedCanonical")).NotTo(HaveOccurred())
		Expect(parent.AddOverride("groups.east.label", "MapOverride")).NotTo(HaveOccurred())
		Expect(parent.InitConfig()).NotTo(HaveOccurred())

		// Direct O(1) lookup for non-slice multi-segment paths (hit and miss)
		labelVal, err := parent.GetConfigValue("groups.east.label")
		Expect(err).NotTo(HaveOccurred())
		Expect(labelVal).To(Equal("MapOverride"))

		child, err := parent.GetSubConfig("groups.east")
		Expect(err).NotTo(HaveOccurred())
		Expect(child.AddOverride("items.[+0].author", "LocalAlias")).NotTo(HaveOccurred())

		// Direct lookup, staged lookup, and Unmarshal all pick LocalAlias over InheritedCanonical
		val, err := child.GetConfigValue("items.[0].author")
		Expect(err).NotTo(HaveOccurred())
		Expect(val).To(Equal("LocalAlias"))

		staged, err := child.GetSubConfig("items.[0]")
		Expect(err).NotTo(HaveOccurred())
		stagedVal, err := staged.GetConfigValue("author")
		Expect(err).NotTo(HaveOccurred())
		Expect(stagedVal).To(Equal("LocalAlias"))

		holder := &ItemsHolder{}
		Expect(child.Unmarshal(holder)).NotTo(HaveOccurred())
		Expect(holder.items).To(HaveLen(1))
		Expect(holder.items[0].author).To(Equal("LocalAlias"))

		// Within the same local scope, canonical spelling still outranks local alias
		Expect(child.AddOverride("items.[0].author", "LocalCanonical")).NotTo(HaveOccurred())
		val2, err := child.GetConfigValue("items.[0].author")
		Expect(err).NotTo(HaveOccurred())
		Expect(val2).To(Equal("LocalCanonical"))

		holder2 := &ItemsHolder{}
		Expect(child.Unmarshal(holder2)).NotTo(HaveOccurred())
		Expect(holder2.items[0].author).To(Equal("LocalCanonical"))
	})

	It("supports uintptr string overrides, rejects non-comparable map keys, applies overrides to typed rows, and isolates cloned typed slices", func() {
		// 1. uintptr string override (valid, out-of-range overflow, and uintptr-to-string formatting)
		type PtrNumCfg struct {
			text string
			addr uintptr
		}
		cPtr := config.NewConfigFor(map[string]any{
			"addr": uintptr(42),
			"text": uintptr(7),
		})
		Expect(cPtr.AddOverride("addr", "43")).NotTo(HaveOccurred())
		Expect(cPtr.InitConfig()).NotTo(HaveOccurred())
		ptrTarget := &PtrNumCfg{}
		Expect(cPtr.Unmarshal(ptrTarget)).NotTo(HaveOccurred())
		Expect(ptrTarget.addr).To(Equal(uintptr(43)))
		Expect(ptrTarget.text).To(Equal("7"))

		cPtrOverflow := config.NewConfigFor(map[string]any{"addr": uintptr(42)})
		Expect(cPtrOverflow.AddOverride("addr", "999999999999999999999999999999")).NotTo(HaveOccurred())
		Expect(cPtrOverflow.InitConfig()).NotTo(HaveOccurred())
		Expect(cPtrOverflow.Unmarshal(&PtrNumCfg{})).To(HaveOccurred())

		// 2. Non-comparable converted map key returns error instead of panicking
		type BadKeyMap struct {
			items map[NonComparableKey]string
		}
		cBadKey := config.NewConfigFor(map[string]any{
			"items": map[string]any{"raw": "val"},
		})
		Expect(cBadKey.InitConfig()).NotTo(HaveOccurred())
		badKeyTarget := &BadKeyMap{}
		Expect(cBadKey.Unmarshal(badKeyTarget)).To(HaveOccurred())
		Expect(badKeyTarget.items).To(BeNil())

		// 3. Descendant overrides apply to assignable typed rows while unoverridden typed rows keep the fast path
		type MatrixStr struct {
			matrix [][]string
		}
		cTypedMat := config.NewConfigFor(map[string]any{
			"matrix": []any{
				[]string{"a", "b"},
				[]string{"c", "d"},
			},
		})
		Expect(cTypedMat.AddOverride("matrix.[0].[1]", "z")).NotTo(HaveOccurred())
		Expect(cTypedMat.InitConfig()).NotTo(HaveOccurred())
		typedMat := &MatrixStr{}
		Expect(cTypedMat.Unmarshal(typedMat)).NotTo(HaveOccurred())
		Expect(typedMat.matrix).To(Equal([][]string{{"a", "z"}, {"c", "d"}}))

		// 4. GetSubConfig clones mutable typed slices so child mutations do not affect the parent
		parent := config.NewConfigFor(map[string]any{
			"service": map[string]any{
				"matrix":   []any{[]string{"a", "b"}},
				"nilRow":   []string(nil),
				"ifaceRow": []error{nil},
			},
		})
		Expect(parent.InitConfig()).NotTo(HaveOccurred())

		child, err := parent.GetSubConfig("service")
		Expect(err).NotTo(HaveOccurred())
		childMat := &MatrixStr{}
		Expect(child.Unmarshal(childMat)).NotTo(HaveOccurred())
		Expect(childMat.matrix).To(Equal([][]string{{"a", "b"}}))

		childMat.matrix[0][0] = "mutated"

		parentSub, err := parent.GetSubConfig("service")
		Expect(err).NotTo(HaveOccurred())
		parentMat := &MatrixStr{}
		Expect(parentSub.Unmarshal(parentMat)).NotTo(HaveOccurred())
		Expect(parentMat.matrix).To(Equal([][]string{{"a", "b"}}))
	})

	It("initializes pointer-receiver TextUnmarshaler maps across fields, slices, and map entries", func() {
		type PtrTextMapHolder struct {
			direct   MutatingPtrTextMap
			replaced TextMap
			byKey    map[string]MutatingPtrTextMap
			list     []MutatingPtrTextMap
		}
		c := config.NewConfigFor(map[string]any{
			"direct":   "a=1",
			"replaced": "r=2",
			"list":     []any{"b=3"},
			"byKey":    map[string]any{"first": "c=4"},
		})
		Expect(c.InitConfig()).NotTo(HaveOccurred())
		target := &PtrTextMapHolder{}
		Expect(c.Unmarshal(target)).NotTo(HaveOccurred())
		Expect(target.direct).To(Equal(MutatingPtrTextMap{"a": "1"}))
		Expect(target.replaced).To(Equal(TextMap{"r": "2"}))
		Expect(target.list).To(Equal([]MutatingPtrTextMap{{"b": "3"}}))
		Expect(target.byKey).To(Equal(map[string]MutatingPtrTextMap{"first": {"c": "4"}}))
	})

	It("traverses typed slice rows in GetConfigValue consistently with bounds checks and literal map keys", func() {
		c := config.NewConfigFor(map[string]any{
			"matrix": []any{[]string{"a", "b"}},
			"ports":  map[string]any{"80": "http"},
		})
		Expect(c.AddOverride("matrix.[+0].[01]", "z")).NotTo(HaveOccurred())
		Expect(c.AddOverride("ports.80", "https")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		v0, err := c.GetConfigValue("matrix.[0].[0]")
		Expect(err).NotTo(HaveOccurred())
		Expect(v0).To(Equal("a"))

		v1, err := c.GetConfigValue("matrix.[0].[1]")
		Expect(err).NotTo(HaveOccurred())
		Expect(v1).To(Equal("z"))

		_, err = c.GetConfigValue("matrix.[0].[2]")
		Expect(err).To(HaveOccurred())
		_, err = c.GetConfigValue("matrix.[0].bad")
		Expect(err).To(HaveOccurred())

		portVal, err := c.GetConfigValue("ports.80")
		Expect(err).NotTo(HaveOccurred())
		Expect(portVal).To(Equal("https"))
	})

	It("deep-clones mutable map elements in typed slices and safely breaks cycles across all clone paths", func() {
		// Mutating a map entry inside a cloned typed slice must not affect the parent config
		type MapMatrix struct {
			rows [][]map[string]string
		}
		origEntry := map[string]string{"a": "1"}
		parent := config.NewConfigFor(map[string]any{
			"service": map[string]any{
				"rows": []any{[]map[string]string{origEntry}},
			},
		})
		Expect(parent.InitConfig()).NotTo(HaveOccurred())

		child, err := parent.GetSubConfig("service")
		Expect(err).NotTo(HaveOccurred())
		childTarget := &MapMatrix{}
		Expect(child.Unmarshal(childTarget)).NotTo(HaveOccurred())
		Expect(childTarget.rows).To(Equal([][]map[string]string{{{"a": "1"}}}))

		childTarget.rows[0][0]["a"] = "mutated"

		parentSub, err := parent.GetSubConfig("service")
		Expect(err).NotTo(HaveOccurred())
		parentTarget := &MapMatrix{}
		Expect(parentSub.Unmarshal(parentTarget)).NotTo(HaveOccurred())
		Expect(parentTarget.rows).To(Equal([][]map[string]string{{{"a": "1"}}}))
		Expect(origEntry["a"]).To(Equal("1"))

		// Cyclic maps, slices, typed slices, and typed maps clone without infinite recursion
		type CyclicSlice []CyclicSlice
		type CyclicMap map[string]CyclicMap

		cyclicMap := map[string]any{}
		cyclicMap["self"] = cyclicMap
		clonedMap := config.DeepCloneMap(cyclicMap)
		Expect(reflect.ValueOf(clonedMap["self"]).Pointer()).To(Equal(reflect.ValueOf(clonedMap).Pointer()))
		Expect(reflect.ValueOf(clonedMap).Pointer()).NotTo(Equal(reflect.ValueOf(cyclicMap).Pointer()))

		cyclicSlice := []any{nil}
		cyclicSlice[0] = cyclicSlice
		clonedSlice := config.DeepCloneSlice(cyclicSlice)
		Expect(reflect.ValueOf(clonedSlice[0]).Pointer()).To(Equal(reflect.ValueOf(clonedSlice).Pointer()))
		Expect(reflect.ValueOf(clonedSlice).Pointer()).NotTo(Equal(reflect.ValueOf(cyclicSlice).Pointer()))
		Expect(config.DeepCloneSlice([]any{})).To(BeEmpty())

		cyclicTypedSlice := CyclicSlice{nil}
		cyclicTypedSlice[0] = cyclicTypedSlice
		cyclicTypedMap := CyclicMap{}
		cyclicTypedMap["self"] = cyclicTypedMap

		mixed := map[string]any{
			"typedSlice": cyclicTypedSlice,
			"emptySlice": []string{},
			"typedMap":   cyclicTypedMap,
			"nilMap":     map[string]string(nil),
			"nilValMap":  map[string]error{"e": nil},
		}
		clonedMixed := config.DeepCloneMap(mixed)
		Expect(clonedMixed["emptySlice"]).To(Equal([]string{}))
		Expect(clonedMixed["nilMap"]).To(Equal(map[string]string(nil)))
		Expect(clonedMixed["nilValMap"]).To(Equal(map[string]error{"e": nil}))
	})

	It("preserves nil typed rows and applies row overrides to typed struct and map elements without dropping siblings", func() {
		// 1. Nil typed row remains nil when a descendant override has no target
		type StrMatrix struct {
			matrix [][]string
		}
		cNilRow := config.NewConfigFor(map[string]any{
			"matrix": []any{
				[]string(nil),
				[]string{"a", "b"},
			},
		})
		Expect(cNilRow.AddOverride("matrix.[0].[0]", "orphan")).NotTo(HaveOccurred())
		Expect(cNilRow.AddOverride("matrix.[1].[1]", "z")).NotTo(HaveOccurred())
		Expect(cNilRow.InitConfig()).NotTo(HaveOccurred())
		strMat := &StrMatrix{}
		Expect(cNilRow.Unmarshal(strMat)).NotTo(HaveOccurred())
		Expect(strMat.matrix).To(HaveLen(2))
		Expect(strMat.matrix[0]).To(BeNil())
		Expect(strMat.matrix[1]).To(Equal([]string{"a", "z"}))

		// 2. Typed struct rows apply overrides onto copies and keep siblings intact
		type NestedItem struct {
			labels map[string]string
			inner  Book
		}
		type NestedItemMatrix struct {
			items [][]NestedItem
		}
		lesMisTitle := "Les Mis"
		monteCristoTitle := "Monte Cristo"
		origBook := Book{author: "Hugo", title: &lesMisTitle, pages: 100}
		siblingBook := Book{author: "Dumas", title: &monteCristoTitle, pages: 200}
		cStructRow := config.NewConfigFor(map[string]any{
			"items": []any{
				[]NestedItem{
					{inner: origBook, labels: map[string]string{"env": "dev"}},
					{inner: siblingBook, labels: map[string]string{"env": "stage"}},
				},
			},
		})
		Expect(cStructRow.AddOverride("items.[0].[0].inner.author", "Zola")).NotTo(HaveOccurred())
		Expect(cStructRow.AddOverride("items.[0].[0].labels.env", "prod")).NotTo(HaveOccurred())
		Expect(cStructRow.InitConfig()).NotTo(HaveOccurred())
		nestedTarget := &NestedItemMatrix{}
		Expect(cStructRow.Unmarshal(nestedTarget)).NotTo(HaveOccurred())
		Expect(nestedTarget.items).To(HaveLen(1))
		Expect(nestedTarget.items[0]).To(HaveLen(2))
		Expect(nestedTarget.items[0][0].inner.author).To(Equal("Zola"))
		Expect(*nestedTarget.items[0][0].inner.title).To(Equal("Les Mis"))
		Expect(nestedTarget.items[0][0].labels["env"]).To(Equal("prod"))
		Expect(nestedTarget.items[0][1].inner.author).To(Equal("Dumas"))
		Expect(origBook.author).To(Equal("Hugo"))

		// Invalid override on a typed struct row (with nil pointer field) returns a conversion error
		type BookMatrix struct {
			books [][]Book
		}
		cStructRowErr := config.NewConfigFor(map[string]any{
			"books": []any{[]Book{{author: "Hugo", pages: 100}}},
		})
		Expect(cStructRowErr.AddOverride("books.[0].[0].title", "New Title")).NotTo(HaveOccurred())
		Expect(cStructRowErr.AddOverride("books.[0].[0].pages", "not-an-int")).NotTo(HaveOccurred())
		Expect(cStructRowErr.InitConfig()).NotTo(HaveOccurred())
		bookMatErr := &BookMatrix{}
		Expect(cStructRowErr.Unmarshal(bookMatErr)).To(HaveOccurred())
		Expect(bookMatErr.books).To(BeNil())

		// 3. Typed map rows apply overrides onto copies, keep siblings intact, and reject unsupported map overrides
		type StrMapMatrix struct {
			maps [][]map[string]string
		}
		origMap := map[string]string{"a": "1", "b": "2"}
		cMapRow := config.NewConfigFor(map[string]any{
			"maps": []any{
				[]map[string]string{origMap, {"c": "3"}},
			},
		})
		Expect(cMapRow.AddOverride("maps.[0].[0].a", "override")).NotTo(HaveOccurred())
		Expect(cMapRow.InitConfig()).NotTo(HaveOccurred())
		mapMat := &StrMapMatrix{}
		Expect(cMapRow.Unmarshal(mapMat)).NotTo(HaveOccurred())
		Expect(mapMat.maps).To(Equal([][]map[string]string{{{"a": "override", "b": "2"}, {"c": "3"}}}))
		Expect(origMap["a"]).To(Equal("1"))

		// Invalid value conversion on a typed map row returns an error
		type IntMapMatrix struct {
			maps [][]map[string]int
		}
		cMapConvErr := config.NewConfigFor(map[string]any{
			"maps": []any{[]map[string]int{{"n": 1}}},
		})
		Expect(cMapConvErr.AddOverride("maps.[0].[0].n", "bad-int")).NotTo(HaveOccurred())
		Expect(cMapConvErr.InitConfig()).NotTo(HaveOccurred())
		intMapErr := &IntMapMatrix{}
		Expect(cMapConvErr.Unmarshal(intMapErr)).To(HaveOccurred())
		Expect(intMapErr.maps).To(BeNil())

		// Non-string-keyed typed map row with descendant override returns a conversion error
		type IntKeyMapMatrix struct {
			maps [][]map[int]string
		}
		cIntKeyErr := config.NewConfigFor(map[string]any{
			"maps": []any{[]map[int]string{{80: "http"}}},
		})
		Expect(cIntKeyErr.AddOverride("maps.[0].[0].80", "https")).NotTo(HaveOccurred())
		Expect(cIntKeyErr.InitConfig()).NotTo(HaveOccurred())
		intKeyMapErr := &IntKeyMapMatrix{}
		Expect(cIntKeyErr.Unmarshal(intKeyMapErr)).To(HaveOccurred())
		Expect(intKeyMapErr.maps).To(BeNil())

		// Nil typed map element with descendant override returns a conversion error
		cNilMapErr := config.NewConfigFor(map[string]any{
			"maps": []any{[]map[string]string{nil}},
		})
		Expect(cNilMapErr.AddOverride("maps.[0].[0].a", "x")).NotTo(HaveOccurred())
		Expect(cNilMapErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cNilMapErr.Unmarshal(&StrMapMatrix{})).To(HaveOccurred())
	})

	It("applies descendant overrides to typed TextMap elements, typed slice fields, cyclic nodes, and typed pointer rows", func() {
		// 1. Typed TextMap slice element with descendant override + string input + whole-element string override
		type TextMapSlice struct {
			items []TextMap
		}
		cTextMap := config.NewConfigFor(map[string]any{
			"items": []any{
				"a=b",
				TextMap{"k": "old"},
				TextMap{"x": "y"},
			},
		})
		Expect(cTextMap.AddOverride("items.[1]", "k=replaced")).NotTo(HaveOccurred())
		Expect(cTextMap.AddOverride("items.[2].x", "z")).NotTo(HaveOccurred())
		Expect(cTextMap.InitConfig()).NotTo(HaveOccurred())
		tmTarget := &TextMapSlice{}
		Expect(cTextMap.Unmarshal(tmTarget)).NotTo(HaveOccurred())
		Expect(tmTarget.items).To(Equal([]TextMap{
			{"a": "b"},
			{"k": "replaced"},
			{"x": "z"},
		}))

		// 2. Cyclic *Node pointer in typed row struct: Name override finishes and leaves Next intact
		type Node struct {
			Next     *Node
			Name     string
			Children []Node
		}
		type NodeWrapper struct {
			Node      *Node
			Tags      []string
			EmptyTags []string
		}
		type NodeMatrix struct {
			items [][]NodeWrapper
		}
		cyclicNode := &Node{Name: "orig", Children: []Node{{Name: "child"}}}
		cyclicNode.Next = cyclicNode
		origTags := []string{"old", "keep"}
		cCycle := config.NewConfigFor(map[string]any{
			"items": []any{
				[]NodeWrapper{
					{Node: cyclicNode, Tags: origTags, EmptyTags: []string{}},
				},
			},
		})
		Expect(cCycle.AddOverride("items.[0].[0].Node.Name", "renamed")).NotTo(HaveOccurred())
		Expect(cCycle.AddOverride("items.[0].[0].Tags.[0]", "new")).NotTo(HaveOccurred())
		Expect(cCycle.AddOverride("items.[0].[0].EmptyTags.[0]", "ignored")).NotTo(HaveOccurred())
		Expect(cCycle.InitConfig()).NotTo(HaveOccurred())
		nodeTarget := &NodeMatrix{}
		Expect(cCycle.Unmarshal(nodeTarget)).NotTo(HaveOccurred())
		Expect(nodeTarget.items[0][0].Node.Name).To(Equal("renamed"))
		Expect(nodeTarget.items[0][0].Node.Next).To(BeIdenticalTo(cyclicNode))
		Expect(cyclicNode.Name).To(Equal("orig"))
		Expect(nodeTarget.items[0][0].Tags).To(Equal([]string{"new", "keep"}))
		Expect(origTags[0]).To(Equal("old"))
		Expect(nodeTarget.items[0][0].EmptyTags).To(BeEmpty())

		// 3. Typed pointer rows []*Book preserve unmodified/nil pointers and override copies of affected pointees
		type BookPtrMatrix struct {
			books [][]*Book
		}
		t1, t2 := "T1", "T2"
		b1 := &Book{author: "Hugo", title: &t1, pages: 100}
		b2 := &Book{author: "Dumas", title: &t2, pages: 200}
		cPtrRow := config.NewConfigFor(map[string]any{
			"books": []any{
				[]*Book{b1, b2, nil},
				[]any{
					map[string]any{"author": "Balzac", "title": "T3", "pages": 300},
					nil,
					"not-a-book",
				},
			},
		})
		Expect(cPtrRow.AddOverride("books.[0].[0].author", "Zola")).NotTo(HaveOccurred())
		Expect(cPtrRow.AddOverride("books.[0].[0].title", "NewT1")).NotTo(HaveOccurred())
		Expect(cPtrRow.AddOverride("books.[1].[0].author", "Flaubert")).NotTo(HaveOccurred())
		Expect(cPtrRow.InitConfig()).NotTo(HaveOccurred())
		ptrMat := &BookPtrMatrix{}
		Expect(cPtrRow.Unmarshal(ptrMat)).NotTo(HaveOccurred())
		Expect(ptrMat.books).To(HaveLen(2))
		Expect(ptrMat.books[0]).To(HaveLen(3))
		Expect(ptrMat.books[0][0].author).To(Equal("Zola"))
		Expect(*ptrMat.books[0][0].title).To(Equal("NewT1"))
		Expect(b1.author).To(Equal("Hugo"))
		Expect(*b1.title).To(Equal("T1"))
		Expect(ptrMat.books[0][1]).To(BeIdenticalTo(b2))
		Expect(ptrMat.books[0][2]).To(BeNil())
		Expect(ptrMat.books[1]).To(HaveLen(2))
		Expect(ptrMat.books[1][0].author).To(Equal("Flaubert"))
		Expect(ptrMat.books[1][1]).To(BeNil())

		// Pointer-slice error cases: whole-element override, nil-pointer override, invalid field override
		cPtrWholeErr := config.NewConfigFor(map[string]any{"books": []any{[]*Book{b1}}})
		Expect(cPtrWholeErr.AddOverride("books.[0].[0]", "bad")).NotTo(HaveOccurred())
		Expect(cPtrWholeErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cPtrWholeErr.Unmarshal(&BookPtrMatrix{})).To(HaveOccurred())

		cPtrNilTypedErr := config.NewConfigFor(map[string]any{"books": []any{[]*Book{nil}}})
		Expect(cPtrNilTypedErr.AddOverride("books.[0].[0].author", "Zola")).NotTo(HaveOccurred())
		Expect(cPtrNilTypedErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cPtrNilTypedErr.Unmarshal(&BookPtrMatrix{})).To(HaveOccurred())

		cPtrNilUntypedErr := config.NewConfigFor(map[string]any{"books": []any{[]any{nil}}})
		Expect(cPtrNilUntypedErr.AddOverride("books.[0].[0].author", "Zola")).NotTo(HaveOccurred())
		Expect(cPtrNilUntypedErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cPtrNilUntypedErr.Unmarshal(&BookPtrMatrix{})).To(HaveOccurred())

		cPtrFieldErr := config.NewConfigFor(map[string]any{"books": []any{[]*Book{b1}}})
		Expect(cPtrFieldErr.AddOverride("books.[0].[0].pages", "bad")).NotTo(HaveOccurred())
		Expect(cPtrFieldErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cPtrFieldErr.Unmarshal(&BookPtrMatrix{})).To(HaveOccurred())

		cPtrObjErr := config.NewConfigFor(map[string]any{"books": []any{[]any{map[string]any{"pages": 1}}}})
		Expect(cPtrObjErr.AddOverride("books.[0].[0].pages", "bad")).NotTo(HaveOccurred())
		Expect(cPtrObjErr.InitConfig()).NotTo(HaveOccurred())
		Expect(cPtrObjErr.Unmarshal(&BookPtrMatrix{})).To(HaveOccurred())
	})

	It("supports typed string-keyed maps in GetConfigValue, staged GetSubConfig on typed slice rows, and DAG clone memoization", func() {
		// 1. Typed string-keyed maps in GetConfigValue (including nested typed maps and missing keys)
		c := config.NewConfigFor(map[string]any{
			"maps":   []any{[]map[string]string{{"a": "1"}}},
			"nested": []any{map[string]map[string]string{"x": {"y": "val"}}},
			"matrix": []any{[]string{"a", "b"}},
		})
		Expect(c.AddOverride("maps.[0].[0].a", "override")).NotTo(HaveOccurred())
		Expect(c.AddOverride("matrix.[+0].[01]", "z")).NotTo(HaveOccurred())
		Expect(c.InitConfig()).NotTo(HaveOccurred())

		vMap, err := c.GetConfigValue("maps.[0].[0].a")
		Expect(err).NotTo(HaveOccurred())
		Expect(vMap).To(Equal("override"))

		vNested, err := c.GetConfigValue("nested.[0].x.y")
		Expect(err).NotTo(HaveOccurred())
		Expect(vNested).To(Equal("val"))

		_, err = c.GetConfigValue("nested.[0].x.missing")
		Expect(err).To(HaveOccurred())

		// 2. Staged GetSubConfig through typed slice rows preserves wrapped key and index metadata
		sub, err := c.GetSubConfig("matrix.[0]")
		Expect(err).NotTo(HaveOccurred())
		stagedVal, err := sub.GetConfigValue("0.[1]")
		Expect(err).NotTo(HaveOccurred())
		Expect(stagedVal).To(Equal("z"))

		// 3. Shared DAG reuses completed clones within a single clone operation without exponential blowup
		leaf := []string{"a"}
		var level any = leaf
		for range 22 {
			level = []any{level, level}
		}
		clonedDAG := config.DeepCloneMap(map[string]any{"root": level})
		rootPair := clonedDAG["root"].([]any)
		Expect(reflect.ValueOf(rootPair[0]).Pointer()).To(Equal(reflect.ValueOf(rootPair[1]).Pointer()))
		Expect(reflect.ValueOf(rootPair[0]).Pointer()).NotTo(Equal(reflect.ValueOf(level.([]any)[0]).Pointer()))
	})
})
