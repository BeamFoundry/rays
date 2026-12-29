package config_test

import (
	"errors"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/BeamFoundry/rays/internal/boot/config"
	"github.com/go-playground/validator/v10"
)

type inlineA struct {
	inner inlineB
}

type inlineB struct {
	next *inlineA
}

type mutualAlpha struct {
	beta *mutualBeta
	name string `validate:"required"`
}

type mutualBeta struct {
	alpha *mutualAlpha
	score int `validate:"gt=0"`
}

type mutualWrapper struct {
	root *mutualAlpha
	book Book
}

type selfRefSlice []selfRefSlice

type selfRefMap map[string]selfRefMap

type selfRefPtr *selfRefPtr

type selfRefPtrSlice *[]selfRefPtrSlice

var _ = Describe("Recursive struct validation", func() {
	It("unmarshals and validates the #75 reproduction struct with a nil self-referential pointer", func() {
		type Node struct {
			next *Node
		}

		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())
		node := &Node{}
		Expect(cfg.Unmarshal(node)).NotTo(HaveOccurred())
		Expect(node.next).To(BeNil())
	})

	It("validates finite pointer-recursive structs and reports localized nested field errors", func() {
		type Node struct {
			next *Node
			name string `validate:"required"`
		}

		// Valid multi-level chain
		cValid := config.NewConfigFor(map[string]any{
			"name": "root",
			"next": map[string]any{
				"name": "child",
				"next": map[string]any{
					"name": "leaf",
				},
			},
		})
		Expect(cValid.InitConfig()).NotTo(HaveOccurred())
		root := &Node{}
		Expect(cValid.Unmarshal(root)).NotTo(HaveOccurred())
		Expect(root.name).To(Equal("root"))
		Expect(root.next.name).To(Equal("child"))
		Expect(root.next.next.name).To(Equal("leaf"))

		// Failing validation on nested child field reports original private field name
		cInvalid := config.NewConfigFor(map[string]any{
			"name": "root",
			"next": map[string]any{
				"name": "",
			},
		})
		Expect(cInvalid.InitConfig()).NotTo(HaveOccurred())
		err := cInvalid.Unmarshal(&Node{})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))
		Expect(err.Error()).To(ContainSubstring("name"))
	})

	It("enforces required and omitempty tags on nil recursive pointers", func() {
		type RequiredNode struct {
			next *RequiredNode `validate:"required"`
		}
		type OptionalNode struct {
			next *OptionalNode `validate:"omitempty"`
		}

		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())

		reqNode := &RequiredNode{}
		err := cfg.Unmarshal(reqNode)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))
		Expect(err.Error()).To(ContainSubstring("next"))
		Expect(reqNode.next).To(BeNil())

		optNode := &OptionalNode{}
		Expect(cfg.Unmarshal(optNode)).NotTo(HaveOccurred())
		Expect(optNode.next).To(BeNil())
	})

	It("validates mutually recursive structs and non-recursive wrappers referencing cyclic types", func() {
		w := &mutualWrapper{
			book: Book{pages: 10},
			root: &mutualAlpha{
				name: "a1",
				beta: &mutualBeta{
					score: 5,
					alpha: &mutualAlpha{name: "a2"},
				},
			},
		}
		Expect(config.Validate(config.NewConfig(), w)).NotTo(HaveOccurred())

		wInvalid := &mutualWrapper{
			book: Book{pages: 10},
			root: &mutualAlpha{
				name: "a1",
				beta: &mutualBeta{score: 0},
			},
		}
		err := config.Validate(config.NewConfig(), wInvalid)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))
		Expect(err.Error()).To(ContainSubstring("score"))
	})

	It("validates recursive slices with heterogeneous depths and nil pointer elements", func() {
		type Tree struct {
			name     string `validate:"required"`
			children []Tree `validate:"dive"`
		}

		cValid := config.NewConfigFor(map[string]any{
			"name": "root",
			"children": []any{
				map[string]any{"name": "leaf"},
				map[string]any{
					"name": "branch",
					"children": []any{
						map[string]any{"name": "grandchild"},
					},
				},
			},
		})
		Expect(cValid.InitConfig()).NotTo(HaveOccurred())
		tree := &Tree{}
		Expect(cValid.Unmarshal(tree)).NotTo(HaveOccurred())
		Expect(tree.name).To(Equal("root"))
		Expect(tree.children).To(HaveLen(2))

		// Empty and nil recursive slices respect required/gt=0 tags
		type RequiredTree struct {
			children []RequiredTree `validate:"required,gt=0,dive"`
		}
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())
		Expect(cfg.Unmarshal(&RequiredTree{})).To(HaveOccurred())
		Expect(config.Validate(cfg, &RequiredTree{children: []RequiredTree{}})).To(HaveOccurred())

		// Slice of recursive pointers with dive,required rejects nil element; dive,omitempty allows it
		type ReqPtrTree struct {
			children []*ReqPtrTree `validate:"dive,required"`
		}
		type OptPtrTree struct {
			name     string        `validate:"required"`
			children []*OptPtrTree `validate:"dive,omitempty"`
		}

		validLeaf := &OptPtrTree{name: "leaf"}
		Expect(config.Validate(cfg, &OptPtrTree{name: "root", children: []*OptPtrTree{validLeaf, nil}})).NotTo(HaveOccurred())

		reqWithNil := &ReqPtrTree{children: []*ReqPtrTree{{}, nil}}
		err := config.Validate(cfg, reqWithNil)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))
	})

	It("validates recursive maps including cyclic map values and cyclic map keys", func() {
		type MapTree struct {
			children map[string]MapTree `validate:"dive"`
			name     string             `validate:"required"`
		}

		cValid := config.NewConfigFor(map[string]any{
			"name": "root",
			"children": map[string]any{
				"first": map[string]any{"name": "one"},
				"second": map[string]any{
					"name": "two",
					"children": map[string]any{
						"nested": map[string]any{"name": "three"},
					},
				},
			},
		})
		Expect(cValid.InitConfig()).NotTo(HaveOccurred())
		Expect(cValid.Unmarshal(&MapTree{})).NotTo(HaveOccurred())

		// Nil and empty recursive maps
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())
		Expect(config.Validate(cfg, &MapTree{name: "nil-children"})).NotTo(HaveOccurred())
		Expect(config.Validate(cfg, &MapTree{name: "empty-children", children: map[string]MapTree{}})).NotTo(HaveOccurred())

		// Pointer-valued recursive map
		type PtrMapTree struct {
			children map[string]*PtrMapTree
			name     string
		}
		Expect(config.Validate(cfg, &PtrMapTree{
			name: "root",
			children: map[string]*PtrMapTree{
				"a": {name: "child"},
				"b": nil,
			},
		})).NotTo(HaveOccurred())

		// Map with cyclic key type
		type KeyNode struct {
			byKey map[*KeyNode]string
		}
		k := &KeyNode{}
		root := &KeyNode{byKey: map[*KeyNode]string{k: "value"}}
		Expect(config.Validate(cfg, root)).NotTo(HaveOccurred())
	})

	It("allows non-cyclic DAGs with shared pointers without false cycle errors", func() {
		type DAGNode struct {
			left  *DAGNode
			right *DAGNode
			value int `validate:"gt=0"`
		}

		cfg := config.NewConfig()
		sharedLeaf := &DAGNode{value: 42}
		root := &DAGNode{left: sharedLeaf, right: sharedLeaf, value: 1}
		Expect(config.Validate(cfg, root)).NotTo(HaveOccurred())

		badLeaf := &DAGNode{value: 0}
		badRoot := &DAGNode{left: badLeaf, right: badLeaf, value: 1}
		err := config.Validate(cfg, badRoot)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("ValidationError"))
		Expect(err.Error()).To(ContainSubstring("value"))
	})

	It("rejects runtime cycles across pointers, slices, and maps with a configError", func() {
		cfg := config.NewConfig()

		// Direct pointer cycle
		type Node struct {
			next *Node
		}
		self := &Node{}
		self.next = self
		err := config.Validate(cfg, self)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("configError"))

		// Indirect pointer cycle
		a := &Node{}
		b := &Node{next: a}
		a.next = b
		err = config.Validate(cfg, a)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("configError"))

		// Slice-of-pointer cycle
		type SliceNode struct {
			children []*SliceNode
		}
		sNode := &SliceNode{}
		sNode.children = []*SliceNode{sNode}
		err = config.Validate(cfg, sNode)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("configError"))

		// Map-of-pointer cycle (value side)
		type MapNode struct {
			byName map[string]*MapNode
		}
		mNode := &MapNode{byName: map[string]*MapNode{}}
		mNode.byName["self"] = mNode
		err = config.Validate(cfg, mNode)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("configError"))

		// Map-of-pointer cycle (key side)
		type MapKeyNode struct {
			byKey map[*MapKeyNode]string
		}
		mkNode := &MapKeyNode{byKey: map[*MapKeyNode]string{}}
		mkNode.byKey[mkNode] = "self"
		err = config.Validate(cfg, mkNode)
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("configError"))

		// Self-referential slice type (type S []S)
		type SliceHolder struct {
			s selfRefSlice
		}
		ss := make(selfRefSlice, 1)
		ss[0] = ss
		err = config.Validate(cfg, &SliceHolder{s: ss})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("configError"))

		// Self-referential map type (type M map[string]M)
		type MapHolder struct {
			m selfRefMap
		}
		sm := selfRefMap{}
		sm["self"] = sm
		err = config.Validate(cfg, &MapHolder{m: sm})
		Expect(err).To(HaveOccurred())
		Expect(err.Name()).To(Equal("configError"))
	})

	It("handles non-addressable cyclic struct values inside maps", func() {
		type Holder struct {
			m selfRefMap
		}
		sm := selfRefMap{"leaf": selfRefMap{}}
		Expect(config.Validate(config.NewConfig(), &Holder{m: sm})).NotTo(HaveOccurred())

		type Entry struct {
			next *Entry
			val  int `validate:"gt=0"`
		}
		type Container struct {
			entries map[string]Entry
		}
		Expect(config.Validate(config.NewConfig(), &Container{
			entries: map[string]Entry{
				"one": {val: 1, next: &Entry{val: 2}},
			},
		})).NotTo(HaveOccurred())
	})

	It("supports unique=Field, zero-value required/omitempty semantics, prefix slice views, and empty cyclic-key maps", func() {
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())

		// unique=Name on recursive slice with heterogeneous depths must not panic and must detect duplicates
		type UniqueTree struct {
			name     string       `validate:"required"`
			children []UniqueTree `validate:"unique=Name,dive"`
		}
		Expect(config.Validate(cfg, &UniqueTree{
			name: "root",
			children: []UniqueTree{
				{name: "alpha"},
				{name: "beta", children: []UniqueTree{{name: "gamma"}}},
			},
		})).NotTo(HaveOccurred())

		dupErr := config.Validate(cfg, &UniqueTree{
			name: "root",
			children: []UniqueTree{
				{name: "alpha"},
				{name: "alpha", children: []UniqueTree{{name: "gamma"}}},
			},
		})
		Expect(dupErr).To(HaveOccurred())
		Expect(dupErr.Name()).To(Equal("ValidationError"))
		Expect(dupErr.Error()).To(ContainSubstring("children"))

		// Zero-value struct elements in recursive slices and maps preserve required and omitempty semantics
		type ReqSliceNode struct {
			children []ReqSliceNode `validate:"dive,required"`
		}
		reqSliceErr := config.Validate(cfg, &ReqSliceNode{children: []ReqSliceNode{{}}})
		Expect(reqSliceErr).To(HaveOccurred())
		Expect(reqSliceErr.Name()).To(Equal("ValidationError"))

		type OptSliceNode struct {
			name     string         `validate:"required"`
			children []OptSliceNode `validate:"dive,omitempty"`
		}
		Expect(config.Validate(cfg, &OptSliceNode{name: "root", children: []OptSliceNode{{}}})).NotTo(HaveOccurred())

		type ReqMapNode struct {
			children map[string]ReqMapNode `validate:"dive,required"`
		}
		reqMapErr := config.Validate(cfg, &ReqMapNode{children: map[string]ReqMapNode{"zero": {}}})
		Expect(reqMapErr).To(HaveOccurred())
		Expect(reqMapErr.Name()).To(Equal("ValidationError"))

		type OptMapNode struct {
			children map[string]OptMapNode `validate:"dive,omitempty"`
			name     string                `validate:"required"`
		}
		Expect(config.Validate(cfg, &OptMapNode{name: "root", children: map[string]OptMapNode{"zero": {}}})).NotTo(HaveOccurred())

		// Non-cyclic prefix slice view sharing a backing array must not trigger a false cycle error
		type PrefixNode struct {
			children []PrefixNode
		}
		nodes := make([]PrefixNode, 2)
		nodes[1].children = nodes[:1]
		Expect(config.Validate(cfg, &PrefixNode{children: nodes})).NotTo(HaveOccurred())

		// Nil map with cyclic key type hits placeholder materialization cleanly
		type EmptyKeyMap struct {
			byKey map[*EmptyKeyMap]string
		}
		ek := &EmptyKeyMap{}
		Expect(config.Validate(cfg, ek)).NotTo(HaveOccurred())
		Expect(ek.byKey).To(BeNil())

		// Non-nil empty slice and map inside heterogeneous parent elements
		type MixedDepth struct {
			name     string
			children []MixedDepth
		}
		Expect(config.Validate(cfg, &MixedDepth{
			children: []MixedDepth{
				{name: "empty", children: []MixedDepth{}},
				{name: "nested", children: []MixedDepth{{name: "leaf"}}},
			},
		})).NotTo(HaveOccurred())

		// Cyclic map with non-nil and nil pointer values merged across entries
		type MergedPtrMap struct {
			children map[string]*MergedPtrMap
			name     string
		}
		Expect(config.Validate(cfg, &MergedPtrMap{
			children: map[string]*MergedPtrMap{
				"nilFirst": nil,
				"concrete": {name: "child"},
			},
		})).NotTo(HaveOccurred())

		// Same-type prefix slice still caught when length matches active slice
		sameView := make([]PrefixNode, 1)
		sameView[0].children = sameView
		cycleErr := config.Validate(cfg, &PrefixNode{children: sameView})
		Expect(cycleErr).To(HaveOccurred())
		Expect(cycleErr.Name()).To(Equal("configError"))
	})

	It("memoizes shared DAG references across pointers, slices, and maps without exponential blowup", func() {
		type DAG struct {
			left  *DAG `validate:"-"`
			right *DAG `validate:"-"`
		}
		// 20-level diamond DAG would have 2^20 = 1,048,576 paths without memoization
		cur := &DAG{}
		for range 20 {
			cur = &DAG{left: cur, right: cur}
		}
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())
		Expect(config.Validate(cfg, cur)).NotTo(HaveOccurred())

		// Shared slice and map references reuse cached shapes and shadow containers
		type SharedSlice struct {
			items []SharedSlice
		}
		leafSlice := []SharedSlice{{items: nil}}
		type SlicePair struct {
			first  []SharedSlice
			second []SharedSlice
		}
		Expect(config.Validate(cfg, &SlicePair{first: leafSlice, second: leafSlice})).NotTo(HaveOccurred())

		type SharedMap struct {
			items map[string]SharedMap
		}
		leafMap := map[string]SharedMap{"a": {items: nil}}
		type MapPair struct {
			first  map[string]SharedMap
			second map[string]SharedMap
		}
		Expect(config.Validate(cfg, &MapPair{first: leafMap, second: leafMap})).NotTo(HaveOccurred())

		// Pure mergeShapes branches: merging shallower then deeper and nil-keyed map with concrete map
		type MapDepth struct {
			items map[string]MapDepth
			name  string
		}
		Expect(config.Validate(cfg, &MapDepth{
			items: map[string]MapDepth{
				"nilFirst": {name: "a"},
				"deeper":   {name: "b", items: map[string]MapDepth{"c": {name: "c"}}},
				"empty":    {name: "d", items: map[string]MapDepth{}},
			},
		})).NotTo(HaveOccurred())
	})

	It("preserves eqfield and nefield semantics for same-typed cyclic sibling fields of unequal depth", func() {
		type DepthNode struct {
			child *DepthNode
		}
		type EqWrapper struct {
			left  *DepthNode
			right *DepthNode `validate:"eqfield=Left"`
		}
		type NeWrapper struct {
			left  *DepthNode
			right *DepthNode `validate:"nefield=Left"`
		}
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())

		// Equal depth
		Expect(config.Validate(cfg, &EqWrapper{left: &DepthNode{}, right: &DepthNode{}})).NotTo(HaveOccurred())
		Expect(config.Validate(cfg, &NeWrapper{left: &DepthNode{}, right: &DepthNode{}})).To(HaveOccurred())

		// Unequal depth (left deeper than right, and right deeper than left)
		Expect(config.Validate(cfg, &EqWrapper{left: &DepthNode{child: &DepthNode{}}, right: &DepthNode{}})).NotTo(HaveOccurred())
		Expect(config.Validate(cfg, &EqWrapper{left: &DepthNode{}, right: &DepthNode{child: &DepthNode{}}})).NotTo(HaveOccurred())
		Expect(config.Validate(cfg, &NeWrapper{left: &DepthNode{child: &DepthNode{}}, right: &DepthNode{}})).To(HaveOccurred())
		Expect(config.Validate(cfg, &NeWrapper{left: &DepthNode{}, right: &DepthNode{child: &DepthNode{}}})).To(HaveOccurred())

		// Non-nil vs nil matches direct validator/v10 semantics (same pointer type string).
		type DirectDepthNode struct {
			Child *DirectDepthNode
		}
		type DirectEqWrapper struct {
			Left  *DirectDepthNode
			Right *DirectDepthNode `validate:"eqfield=Left"`
		}
		type DirectNeWrapper struct {
			Left  *DirectDepthNode
			Right *DirectDepthNode `validate:"nefield=Left"`
		}
		directEqErr := cfg.ValidateExported(&DirectEqWrapper{Left: &DirectDepthNode{}, Right: nil})
		Expect(config.Validate(cfg, &EqWrapper{left: &DepthNode{}, right: nil}) != nil).To(Equal(directEqErr != nil))
		directNeErr := cfg.ValidateExported(&DirectNeWrapper{Left: &DirectDepthNode{}, Right: nil})
		Expect(config.Validate(cfg, &NeWrapper{left: &DepthNode{}, right: nil}) != nil).To(Equal(directNeErr != nil))
	})

	It("handles deep left-only chains, dual independent diamond DAGs, and validate:'-' cyclic fields in O(N)", func() {
		type DualNode struct {
			left  *DualNode
			right *DualNode
		}
		// 24-element left-only chain would allocate gigabytes if reflect.StructOf expanded siblings
		chain := &DualNode{}
		for range 24 {
			chain = &DualNode{left: chain}
		}
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())
		Expect(config.Validate(cfg, chain)).NotTo(HaveOccurred())

		// Two independent 20-level diamond DAGs in sibling fields (previously exponential mergeShapes)
		makeDiamond := func(depth int) *DualNode {
			cur := &DualNode{}
			for range depth {
				cur = &DualNode{left: cur, right: cur}
			}
			return cur
		}
		Expect(config.Validate(cfg, &DualNode{left: makeDiamond(20), right: makeDiamond(20)})).NotTo(HaveOccurred())

		// Cyclic field tagged validate:"-" skips validating child fields while still rejecting runtime cycles
		type SkippedNode struct {
			next *SkippedNode `validate:"-"`
			name string       `validate:"required"`
		}
		Expect(config.Validate(cfg, &SkippedNode{name: "root", next: &SkippedNode{name: ""}})).NotTo(HaveOccurred())

		cyclicSkip := &SkippedNode{name: "root"}
		cyclicSkip.next = cyclicSkip
		cycleErr := config.Validate(cfg, cyclicSkip)
		Expect(cycleErr).To(HaveOccurred())
		Expect(cycleErr.Name()).To(Equal("configError"))

		// Cover tag-free acyclic container fields and value-typed cyclic struct fields inside leaves
		type InnerCyclic struct {
			next *InnerCyclic
		}
		type RichCyclic struct {
			ptr   *string
			meta  map[string]string
			next  *RichCyclic
			inner InnerCyclic
			tags  []string
			book  Book
		}
		type RichWrapper struct {
			embedded RichCyclic
		}
		s := "ok"
		rw := &RichWrapper{
			embedded: RichCyclic{
				ptr:   &s,
				tags:  []string{"a"},
				meta:  map[string]string{"k": "v"},
				book:  Book{pages: 10},
				inner: InnerCyclic{next: nil},
				next:  nil,
			},
		}
		Expect(config.Validate(cfg, rw)).NotTo(HaveOccurred())

		// Non-ValidationErrors failure returned by MessageSourceValidator propagates cleanly on cyclic types
		cFail := config.NewConfig()
		cFail.SetValidator(failingMessageValidator{err: errors.New("validator boom")})
		valErr := config.Validate(cFail, rw)
		Expect(valErr).To(HaveOccurred())
		Expect(valErr.Error()).To(ContainSubstring("validator boom"))
	})

	It("handles Cycle 4 validation semantics: full ValidationErrors unwrap, container leaf kinds, inline cyclic structs, map key identity, mode-aware DAG completion, tagged namespaces, and descent rules", func() {
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())

		// 1. ValidationError.Unwrap returns the full validator.ValidationErrors collection
		type MultiErrNode struct {
			next *MultiErrNode
			name string `validate:"required"`
		}
		multiErr := config.Validate(cfg, &MultiErrNode{name: "", next: &MultiErrNode{name: ""}})
		Expect(multiErr).To(HaveOccurred())
		var unwrappedErrs validator.ValidationErrors
		Expect(errors.As(multiErr, &unwrappedErrs)).To(BeTrue())
		Expect(unwrappedErrs).To(HaveLen(2))

		// 2. Container element kinds preserved in leafElemType
		type PtrChildren struct {
			children []*PtrChildren `validate:"dive,required"`
		}
		Expect(config.Validate(cfg, &PtrChildren{children: []*PtrChildren{{}}})).NotTo(HaveOccurred())

		type SliceHolder struct {
			s selfRefSlice `validate:"dive,min=1"`
		}
		sliceMinErr := config.Validate(cfg, &SliceHolder{s: selfRefSlice{selfRefSlice{}}})
		Expect(sliceMinErr).To(HaveOccurred())
		Expect(sliceMinErr.Name()).To(Equal("ValidationError"))

		// 3. Inline mutually recursive struct preserves zero-value semantics for dive,required
		type InlineWrap struct {
			items []inlineA `validate:"dive,required"`
		}
		Expect(config.Validate(cfg, &InlineWrap{items: []inlineA{{inner: inlineB{next: &inlineA{}}}}})).NotTo(HaveOccurred())

		// 4. Distinct cyclic pointer map keys do not collapse onto runtime.zerobase; nil key stays nil
		type KeyedNode struct {
			byKey map[*KeyedNode]int `validate:"len=3"`
		}
		k1 := &KeyedNode{}
		k2 := &KeyedNode{}
		Expect(config.Validate(cfg, &KeyedNode{byKey: map[*KeyedNode]int{k1: 1, k2: 2, nil: 3}})).NotTo(HaveOccurred())

		// Value-typed cyclic struct map key
		type ValKey struct {
			next *ValKey
		}
		type ValKeyMap struct {
			byVal map[ValKey]int `validate:"len=1"`
		}
		Expect(config.Validate(cfg, &ValKeyMap{byVal: map[ValKey]int{{next: nil}: 1}})).NotTo(HaveOccurred())

		// Shared node visited twice under modeSkip hits skip completion cache
		type TwoSkips struct {
			first  *MultiErrNode `validate:"-"`
			second *MultiErrNode `validate:"-"`
		}
		sharedSkipTarget := &MultiErrNode{name: ""}
		Expect(config.Validate(cfg, &TwoSkips{first: sharedSkipTarget, second: sharedSkipTarget})).NotTo(HaveOccurred())

		// 5. Mode-aware completion: skipValidate visit must not suppress later full validation on shared node
		type SharedSkip struct {
			skip  *SharedSkip `validate:"-"`
			check *SharedSkip
			name  string `validate:"required"`
		}
		badShared := &SharedSkip{name: ""}
		skipErr := config.Validate(cfg, &SharedSkip{name: "root", skip: badShared, check: badShared})
		Expect(skipErr).To(HaveOccurred())
		Expect(skipErr.Name()).To(Equal("ValidationError"))

		// omitZero visit must not suppress later full dive validation on shared slice,
		// and a second omitZero visit reuses the omitZero completion entry
		type SharedSliceWrap struct {
			omit  []MultiErrNode `validate:"dive,omitempty"`
			omit2 []MultiErrNode `validate:"dive,omitempty"`
			full  []MultiErrNode `validate:"dive"`
		}
		sharedZero := []MultiErrNode{{name: ""}}
		omitThenFullErr := config.Validate(cfg, &SharedSliceWrap{omit: sharedZero, omit2: sharedZero, full: sharedZero})
		Expect(omitThenFullErr).To(HaveOccurred())
		Expect(omitThenFullErr.Name()).To(Equal("ValidationError"))

		// 6. Full rebased tagged namespaces and StructNamespace on FieldError
		type TaggedNode struct {
			next *TaggedNode `config:"next-node"`
			name string      `config:"node-name" validate:"required"`
		}
		taggedErr := config.Validate(cfg, &TaggedNode{name: "", next: &TaggedNode{name: ""}})
		Expect(taggedErr).To(HaveOccurred())
		var taggedValErrs validator.ValidationErrors
		Expect(errors.As(taggedErr, &taggedValErrs)).To(BeTrue())
		Expect(taggedValErrs[1].Namespace()).To(Equal("TaggedNode.next-node.node-name"))
		Expect(taggedValErrs[1].StructNamespace()).To(Equal("TaggedNode.Next.Name"))

		// 7. Validator descent rules: structonly, omitempty on zero inline struct, and slice/map without dive
		type StructOnlyWrap struct {
			child MultiErrNode `validate:"structonly"`
		}
		Expect(config.Validate(cfg, &StructOnlyWrap{child: MultiErrNode{name: ""}})).NotTo(HaveOccurred())

		type OmitZeroStructWrap struct {
			child MultiErrNode `validate:"omitempty"`
		}
		Expect(config.Validate(cfg, &OmitZeroStructWrap{child: MultiErrNode{}})).NotTo(HaveOccurred())

		type NoDiveWrap struct {
			m     map[string]MultiErrNode
			slice []MultiErrNode
		}
		Expect(config.Validate(cfg, &NoDiveWrap{
			slice: []MultiErrNode{{name: ""}},
			m:     map[string]MultiErrNode{"bad": {name: ""}},
		})).NotTo(HaveOccurred())
	})

	It("handles Cycle 5 validation semantics: keys/endkeys omitempty, nested dive depths, unique=Field on []*N, omitzero, and nostructlevel", func() {
		cfg := config.NewConfig()
		Expect(cfg.InitConfig()).NotTo(HaveOccurred())

		// 1. Map-key omitempty between keys and endkeys must not suppress required validation on zero map values
		type ReqValNode struct {
			next *ReqValNode
			name string `validate:"required"`
		}
		type KeyOmitMapWrap struct {
			items map[string]ReqValNode `validate:"dive,keys,omitempty,endkeys"`
		}
		keyOmitErr := config.Validate(cfg, &KeyOmitMapWrap{items: map[string]ReqValNode{"a": {}}})
		Expect(keyOmitErr).To(HaveOccurred())
		Expect(keyOmitErr.Name()).To(Equal("ValidationError"))

		// 2. Preserve every container level requested by repeated dive directives (slices and maps)
		type SimpleNode struct {
			next *SimpleNode
		}
		type TripleDiveSlice struct {
			items [][][]SimpleNode `validate:"dive,dive,dive"`
		}
		Expect(config.Validate(cfg, &TripleDiveSlice{items: [][][]SimpleNode{{{{next: nil}}}}})).NotTo(HaveOccurred())

		type DoubleDiveMap struct {
			items map[string]map[string]SimpleNode `validate:"dive,dive"`
		}
		Expect(config.Validate(cfg, &DoubleDiveMap{items: map[string]map[string]SimpleNode{"a": {"b": {next: nil}}}})).NotTo(HaveOccurred())

		// Extra dive on an empty slice hits leafTypeWithDepth fallback cleanly without panicking
		type EmptyExtraDive struct {
			items []SimpleNode `validate:"dive,dive,dive"`
		}
		Expect(config.Validate(cfg, &EmptyExtraDive{items: []SimpleNode{}})).NotTo(HaveOccurred())

		// 3. unique=Name on recursive pointer slice ([]*N) must not panic and must catch duplicates
		type UniquePtrNode struct {
			name     string           `validate:"required"`
			children []*UniquePtrNode `validate:"unique=Name,dive"`
		}
		Expect(config.Validate(cfg, &UniquePtrNode{
			name:     "root",
			children: []*UniquePtrNode{{name: "alpha"}, {name: "beta"}},
		})).NotTo(HaveOccurred())

		dupPtrErr := config.Validate(cfg, &UniquePtrNode{
			name:     "root",
			children: []*UniquePtrNode{{name: "dup"}, {name: "dup"}},
		})
		Expect(dupPtrErr).To(HaveOccurred())
		Expect(dupPtrErr.Name()).To(Equal("ValidationError"))

		// 4. omitzero on zero struct and nostructlevel skip child field validation
		type OmitZeroNode struct {
			next  *OmitZeroNode
			inner ReqValNode `validate:"omitzero"`
		}
		Expect(config.Validate(cfg, &OmitZeroNode{next: nil, inner: ReqValNode{next: nil}})).NotTo(HaveOccurred())

		type NoStructLevelNode struct {
			inner ReqValNode `validate:"nostructlevel"`
		}
		Expect(config.Validate(cfg, &NoStructLevelNode{inner: ReqValNode{name: ""}})).NotTo(HaveOccurred())

		// 5. Cycle 6: acyclic map value under dive,dive; pointer-wrapped nested dive; and outer dive not leaking into inner container
		type AcyclicValMap struct {
			items map[*SimpleNode]int `validate:"dive,dive"`
		}
		Expect(config.Validate(cfg, &AcyclicValMap{items: nil})).NotTo(HaveOccurred())

		type PtrTripleDive struct {
			items *[][][]SimpleNode `validate:"dive,dive,dive"`
		}
		triple := [][][]SimpleNode{{{{next: nil}}}}
		Expect(config.Validate(cfg, &PtrTripleDive{items: &triple})).NotTo(HaveOccurred())

		type OuterDiveOnly struct {
			items [][]ReqValNode `validate:"dive"`
		}
		Expect(config.Validate(cfg, &OuterDiveOnly{items: [][]ReqValNode{{{name: ""}}}})).NotTo(HaveOccurred())

		type OuterDivePtrInner struct {
			items []*[]ReqValNode `validate:"dive"`
		}
		innerSlice := []ReqValNode{{name: ""}}
		Expect(config.Validate(cfg, &OuterDivePtrInner{items: []*[]ReqValNode{&innerSlice}})).NotTo(HaveOccurred())

		type NoDivePtrSlice struct {
			items *[]ReqValNode
		}
		Expect(config.Validate(cfg, &NoDivePtrSlice{items: &innerSlice})).NotTo(HaveOccurred())

		type SelfPtrWrapper struct {
			ptr selfRefPtr
		}
		Expect(config.Validate(cfg, &SelfPtrWrapper{ptr: nil})).NotTo(HaveOccurred())

		// 6. Cycle 7: exact dive directive matching, repeated pointer projection guard,
		//    acyclic element/key tag preservation, per-level dive,omitempty, and map keys gating.
		type DiveSubstringParam struct {
			mode  string
			items []ReqValNode `validate:"required_if=Mode dive"`
		}
		Expect(config.Validate(cfg, &DiveSubstringParam{mode: "other", items: []ReqValNode{{name: ""}}})).NotTo(HaveOccurred())

		type SelfPtrDoubleDive struct {
			ptr selfRefPtr `validate:"omitempty,dive,dive"`
		}
		Expect(config.Validate(cfg, &SelfPtrDoubleDive{ptr: nil})).NotTo(HaveOccurred())

		type AcyclicEntry struct {
			name string `validate:"required"`
		}
		type CyclicKeyAcyclicVal struct {
			items map[*SimpleNode]AcyclicEntry `validate:"dive"`
		}
		acyclicValErr := config.Validate(cfg, &CyclicKeyAcyclicVal{items: map[*SimpleNode]AcyclicEntry{nil: {name: ""}}})
		Expect(acyclicValErr).To(HaveOccurred())
		Expect(acyclicValErr.Name()).To(Equal("ValidationError"))

		type AcyclicKeyCyclicValWithKeys struct {
			items map[AcyclicEntry]*SimpleNode `validate:"dive,keys,required,endkeys"`
		}
		acyclicKeyErr := config.Validate(cfg, &AcyclicKeyCyclicValWithKeys{items: map[AcyclicEntry]*SimpleNode{{name: ""}: nil}})
		Expect(acyclicKeyErr).To(HaveOccurred())
		Expect(acyclicKeyErr.Name()).To(Equal("ValidationError"))

		type AcyclicKeyCyclicValNoKeys struct {
			items map[AcyclicEntry]*SimpleNode `validate:"dive"`
		}
		Expect(config.Validate(cfg, &AcyclicKeyCyclicValNoKeys{items: map[AcyclicEntry]*SimpleNode{{name: ""}: nil}})).NotTo(HaveOccurred())

		type CyclicKeyNoKeys struct {
			items map[*ReqValNode]int `validate:"dive"`
		}
		Expect(config.Validate(cfg, &CyclicKeyNoKeys{items: map[*ReqValNode]int{{name: ""}: 1}})).NotTo(HaveOccurred())

		type CyclicKeyWithKeys struct {
			items map[*ReqValNode]int `validate:"dive,keys,required,endkeys"`
		}
		Expect(config.Validate(cfg, &CyclicKeyWithKeys{items: map[*ReqValNode]int{{name: ""}: 1}})).NotTo(HaveOccurred())

		type InnerDiveOmitEmpty struct {
			items [][]ReqValNode `validate:"dive,dive,omitempty"`
		}
		Expect(config.Validate(cfg, &InnerDiveOmitEmpty{items: [][]ReqValNode{{{name: ""}}}})).NotTo(HaveOccurred())

		type OuterDiveOmitEmpty struct {
			items [][]ReqValNode `validate:"dive,omitempty,dive"`
		}
		outerOmitErr := config.Validate(cfg, &OuterDiveOmitEmpty{items: [][]ReqValNode{{{name: ""}}}})
		Expect(outerOmitErr).To(HaveOccurred())
		Expect(outerOmitErr.Name()).To(Equal("ValidationError"))

		// 7. Cycle 8: post-dive omitzero/structonly/nostructlevel and pointer-to-slice recursion across dive depths.
		type DiveOmitZero struct {
			children []ReqValNode `validate:"dive,omitzero"`
		}
		Expect(config.Validate(cfg, &DiveOmitZero{children: []ReqValNode{{name: ""}}})).NotTo(HaveOccurred())

		type DiveStructOnly struct {
			children []ReqValNode `validate:"dive,structonly"`
		}
		Expect(config.Validate(cfg, &DiveStructOnly{children: []ReqValNode{{name: ""}}})).NotTo(HaveOccurred())

		type SelfPtrSliceTripleDive struct {
			items selfRefPtrSlice `validate:"dive,dive,dive"`
		}
		leaf := []selfRefPtrSlice{nil}
		var l3 selfRefPtrSlice = &leaf
		mid := []selfRefPtrSlice{l3}
		var l2 selfRefPtrSlice = &mid
		top := []selfRefPtrSlice{l2}
		var l1 selfRefPtrSlice = &top
		Expect(config.Validate(cfg, &SelfPtrSliceTripleDive{items: l1})).NotTo(HaveOccurred())

		// 8. Cycle 9: eqfield on recursive pointer map keys, distinct cyclic pointer fields
		//    inside struct map keys, non-struct cyclic pointer map keys, and triple-pointer nil.
		type PtrKeyEqField struct {
			expected *SimpleNode
			items    map[*SimpleNode]int `validate:"dive,keys,eqfield=Expected,endkeys"`
		}
		k1 := &SimpleNode{next: nil}
		k2 := &SimpleNode{next: nil}
		ptrKeyHolder := &PtrKeyEqField{expected: k1, items: map[*SimpleNode]int{k1: 1, k2: 2}}
		Expect(config.Validate(cfg, ptrKeyHolder) == nil).To(Equal(cfg.ValidateExported(&struct {
			Expected *SimpleNode
			Items    map[*SimpleNode]int `validate:"dive,keys,eqfield=Expected,endkeys"`
		}{Expected: k1, Items: map[*SimpleNode]int{k1: 1, k2: 2}}) == nil))

		type CyclicStructMapKeyLen struct {
			items map[SimpleNode]int `validate:"len=2"`
		}
		sk1 := SimpleNode{next: &SimpleNode{next: nil}}
		sk2 := SimpleNode{next: &SimpleNode{next: nil}}
		Expect(config.Validate(cfg, &CyclicStructMapKeyLen{items: map[SimpleNode]int{sk1: 1, sk2: 2}})).NotTo(HaveOccurred())

		type SharedInnerPtrKeyLen struct {
			items map[SimpleNode]int `validate:"len=1"`
		}
		shared := &SimpleNode{next: nil}
		Expect(config.Validate(cfg, &SharedInnerPtrKeyLen{
			items: map[SimpleNode]int{{next: shared}: 1, {next: shared}: 2},
		})).NotTo(HaveOccurred())

		type NonStructPtrMapKey struct {
			items map[*selfRefSlice]int `validate:"len=2"`
		}
		var s1, s2 selfRefSlice
		Expect(config.Validate(cfg, &NonStructPtrMapKey{items: map[*selfRefSlice]int{&s1: 1, &s2: 2}})).NotTo(HaveOccurred())

		type TriplePtrRequired struct {
			item ***SimpleNode `validate:"required"`
		}
		var nilNode *SimpleNode
		pn := &nilNode
		tripleErr := config.Validate(cfg, &TriplePtrRequired{item: &pn})
		Expect(tripleErr).To(HaveOccurred())
		Expect(tripleErr.Name()).To(Equal("ValidationError"))

		// 9. Cycle 10: unique=Next compares pointee values, and terminal map struct keys stay distinct.
		type NamedPtrNode struct {
			next *NamedPtrNode
			name string
		}
		type UniquePointeeHolder struct {
			items []NamedPtrNode `validate:"unique=Next"`
		}
		dupPointeeErr := config.Validate(cfg, &UniquePointeeHolder{
			items: []NamedPtrNode{
				{next: &NamedPtrNode{name: "same", next: nil}},
				{next: &NamedPtrNode{name: "same", next: nil}},
			},
		})
		Expect(dupPointeeErr).To(HaveOccurred())
		Expect(dupPointeeErr.Name()).To(Equal("ValidationError"))
		Expect(config.Validate(cfg, &UniquePointeeHolder{
			items: []NamedPtrNode{
				{next: &NamedPtrNode{name: "same", next: nil}},
				{next: &NamedPtrNode{name: "different", next: nil}},
			},
		})).NotTo(HaveOccurred())

		type KeyWithID struct {
			next *KeyWithID
			id   int
		}
		type TerminalMapNode struct {
			items map[KeyWithID]struct{}
		}
		type EqCSFieldTerminalMap struct {
			node    *TerminalMapNode
			compare map[string]int `validate:"eqcsfield=Node.Items"`
		}
		twoKeys := &TerminalMapNode{
			items: map[KeyWithID]struct{}{
				{id: 1, next: nil}: {},
				{id: 2, next: nil}: {},
			},
		}
		Expect(config.Validate(cfg, &EqCSFieldTerminalMap{
			node:    twoKeys,
			compare: map[string]int{"a": 1, "b": 2},
		})).NotTo(HaveOccurred())
		mismatchErr := config.Validate(cfg, &EqCSFieldTerminalMap{
			node:    twoKeys,
			compare: map[string]int{"a": 1},
		})
		Expect(mismatchErr).To(HaveOccurred())
		Expect(mismatchErr.Name()).To(Equal("ValidationError"))

		// 10. Cycle 11: struct-key required/eqfield semantics and nil non-struct pointer map keys.
		type StructKeyRequired struct {
			items map[KeyWithID]int `validate:"dive,keys,required,endkeys"`
		}
		zeroKeyErr := config.Validate(cfg, &StructKeyRequired{items: map[KeyWithID]int{{}: 1}})
		Expect(zeroKeyErr).To(HaveOccurred())
		Expect(zeroKeyErr.Name()).To(Equal("ValidationError"))
		Expect(config.Validate(cfg, &StructKeyRequired{items: map[KeyWithID]int{{id: 1}: 1}})).NotTo(HaveOccurred())

		type StructKeyEqField struct {
			items    map[KeyWithID]int `validate:"dive,keys,eqfield=Expected,endkeys"`
			expected KeyWithID
		}
		Expect(config.Validate(cfg, &StructKeyEqField{
			expected: KeyWithID{id: 1},
			items:    map[KeyWithID]int{{id: 1}: 1},
		})).NotTo(HaveOccurred())

		type NilNonStructPtrKeyOmitEmpty struct {
			items map[*selfRefSlice]int `validate:"dive,keys,omitempty,min=1,endkeys"`
		}
		Expect(config.Validate(cfg, &NilNonStructPtrKeyOmitEmpty{items: map[*selfRefSlice]int{nil: 1}})).NotTo(HaveOccurred())

		type NilNonStructPtrKeyRequired struct {
			items map[*selfRefSlice]int `validate:"dive,keys,required,endkeys"`
		}
		nilPtrKeyErr := config.Validate(cfg, &NilNonStructPtrKeyRequired{items: map[*selfRefSlice]int{nil: 1}})
		Expect(nilPtrKeyErr).To(HaveOccurred())
		Expect(nilPtrKeyErr.Name()).To(Equal("ValidationError"))
	})
})
