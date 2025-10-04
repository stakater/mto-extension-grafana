package simplejson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"gopkg.in/yaml.v3"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// ptr returns a pointer to the given string.
func ptr(s string) *string {
	return &s
}

type unmarshalable struct {
	Ch chan int
}
type badMarshaler struct{}

func (badMarshaler) MarshalJSON() ([]byte, error) {
	//return []byte("{invalid json"), nil
	return []byte("[]"), nil // valid JSON array, but not a map
}

var _ = Describe("Simplejson", Label("simplejson"), func() {
	type testTestData struct {
		StringArray     []string         `json:"string_array,omitempty" yaml:"string_array,omitempty"`
		StringArrayNull []*string        `json:"string_array_null,omitempty" yaml:"string_array_null,omitempty"`
		Array           []any            `json:"array,omitempty" yaml:"array,omitempty"`
		ArrayWithSubs   []map[string]any `json:"arraywithsubs,omitempty" yaml:"arraywithsubs,omitempty"`
		Int             int              `json:"int,omitempty" yaml:"int,omitempty"`
		Float           float64          `json:"float,omitempty" yaml:"float,omitempty"`
		String          string           `json:"string,omitempty" yaml:"string,omitempty"`
		Bool            bool             `json:"bool,omitempty" yaml:"bool,omitempty"`
		SubObj          map[string]any   `json:"sub_obj,omitempty" yaml:"sub_obj,omitempty"`
		BigNum          int64            `json:"bignum,omitempty" yaml:"bignum,omitempty"`
		Uint64          uint64           `json:"uint64,omitempty" yaml:"uint64,omitempty"`
	}
	type testData struct {
		Test testTestData `json:"test,omitempty" yaml:"test,omitempty"`
	}

	testdata := []byte(`{
	"test": {
		"string_array": ["asdf", "ghjk", "zxcv"],
		"string_array_null": ["abc", null, "efg"],
		"array": [1, "2", 3],
		"arraywithsubs": [{"subkeyone": 1},
		{"subkeytwo": 2, "subkeythree": 3}],
		"int": 10,
		"float": 5.150,
		"string": "simplejson",
		"bool": true,
		"sub_obj": {"a": 1},
		"bignum": 9223372036854775807,
		"uint64": 18446744073709551615
	}
}`)
	testtype := testData{
		Test: testTestData{
			StringArray:     []string{"asdf", "ghjk", "zxcv"},
			StringArrayNull: []*string{ptr("abc"), nil, ptr("efg")},
			Array:           []any{1, "2", 3},
			ArrayWithSubs:   []map[string]any{{"subkeyone": 1}, {"subkeytwo": 2, "subkeythree": 3}},
			Int:             10,
			Float:           5.150,
			String:          "simplejson",
			Bool:            true,
			SubObj:          map[string]interface{}{"a": 1},
			BigNum:          9223372036854775807,
			Uint64:          18446744073709551615,
		},
	}
	var js *Json
	var err error

	It("should return a non-empty version", func(ctx SpecContext) {
		log := logf.FromContext(ctx).WithName("simplejson_test")
		ver := Version()
		log.Info("Simplejson version", "version", ver)
		Expect(ver).NotTo(BeEmpty())
	})

	Context("when loading from a DB", Ordered, func() {
		var js *Json
		var err error

		BeforeAll(func() {
			js = New()
			Expect(js).NotTo(BeNil())
		})

		It("should work with empty data", func() {
			var res []byte
			js = &Json{}
			res, err = js.ToDB()
			Expect(err).To(BeNil())
			Expect(res).To(BeNil())
		})

		It("should load", func() {
			err = js.FromDB(testdata)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(js).NotTo(BeNil())

			var intVal int
			var strVal string
			intVal, err = js.Get("test").Get("int").Int()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(intVal).To(Equal(10))

			strVal = js.Get("test").Get("string").MustString()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(strVal).To(Equal("simplejson"))
		})

		It("should export to DB", func() {
			value, err := js.Encode()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(value).ToNot(BeNil())

			Expect(js.ToDB()).ToNot(BeNil())
			Expect(js.ToDB()).ToNot(Equal([]byte{}))
			Expect(js.Value()).ToNot(BeNil())
			Expect(js.Value()).ToNot(Equal([]byte{}))
		})

		It("should encode and encode pretty", func() {
			res, err := js.Encode()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(res).ToNot(BeNil())
			Expect(res).ToNot(Equal([]byte{}))

			res, err = js.EncodePretty()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(res).ToNot(BeNil())
			Expect(res).ToNot(Equal([]byte{}))
		})
	})

	Context("when creating a new instance with NewFromAny", Ordered, func() {
		var (
			js  *Json
			err error
		)
		var (
			testdata = map[string]interface{}{
				"test": map[string]interface{}{
					"int":    10,
					"string": "simplejson",
				},
			}
			encoded = []byte(`{"test":{"int":10,"string":"simplejson"}}`)
			pretty  = []byte(`{
  "test": {
    "int": 10,
    "string": "simplejson"
  }
}`)
		)

		BeforeEach(func() {
			js = NewFromAny(any(testdata))
			Expect(js).NotTo(BeNil())
		})

		It("should get a value", func() {
			var (
				value  *Json
				intVal int
				strVal string
			)
			value = js.Get("test").Get("int")
			intVal, err = value.Int()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(intVal).To(Equal(10))

			value = js.Get("test").Get("string")
			strVal = value.MustString()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(strVal).To(Equal("simplejson"))
		})

		It("should encode and encode pretty", func() {
			res, err := js.Encode()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(res).To(Equal(encoded))

			res, err = js.EncodePretty()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(res).To(Equal(pretty))
		})

		It("should handle pointer to struct", func() {
			type myStruct struct{ X int }
			s := &myStruct{X: 42}
			js := NewFromAny(s)
			Expect(js).NotTo(BeNil())
			m, ok := js.data.(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(m["X"]).To(Equal(float64(42)))
		})

		It("should handle marshal error", func() {
			shouldPanic := func() {
				NewFromAny(unmarshalable{Ch: make(chan int)})
			}

			Expect(shouldPanic).To(PanicWith("NewFromAny json.Marshal failed"))
		})

		It("should panic on unmarshal error", func() {
			shouldPanic := func() {
				NewFromAny(badMarshaler{})
			}

			Expect(shouldPanic).Should(Panic())
		})
	})

	Context("when creating a new instance with NewJson", Ordered, func() {
		var js *Json
		var err error

		BeforeEach(func() {
			js, err = NewJson(testdata)
			Expect(js).NotTo(BeNil())
			Expect(err).ShouldNot(HaveOccurred())
		})

		It("should CheckGet for existing and missing keys", func() {
			_, ok := js.CheckGet("test")
			Expect(ok).To(BeTrue())

			_, ok = js.CheckGet("missing_key")
			Expect(ok).To(BeFalse())
		})

		It("should get arraywithsubs values", func() {
			aws := js.Get("test").Get("arraywithsubs")
			Expect(aws).NotTo(BeNil())

			var awsval int

			awsval, err = aws.GetIndex(0).Get("subkeyone").Int()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(awsval).To(Equal(1))

			awsval, err = aws.GetIndex(1).Get("subkeytwo").Int()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(awsval).To(Equal(2))

			awsval, err = aws.GetIndex(1).Get("subkeythree").Int()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(awsval).To(Equal(3))
		})

		It("should get array values and types", func() {
			arr := js.Get("test").Get("array")
			Expect(arr).NotTo(BeNil())

			val, ok := arr.CheckGetIndex(0)
			Expect(ok).To(BeTrue())

			valInt, _ := val.Int()
			Expect(valInt).To(Equal(1))

			val, ok = arr.CheckGetIndex(1)
			Expect(ok).To(BeTrue())

			valStr, _ := val.String()
			Expect(valStr).To(Equal("2"))

			val, ok = arr.CheckGetIndex(2)
			Expect(ok).To(BeTrue())

			valInt, _ = val.Int()
			Expect(valInt).To(Equal(3))

			valNil, ok := arr.CheckGetIndex(3)
			Expect(ok).To(BeFalse())
			Expect(valNil).To(BeNil())
		})

		It("should get int, float, string, bool", func() {
			By("checking type int", func() {
				intObj := js.Get("test").Get("int")

				i, err := intObj.Int()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(i).To(Equal(10))

				i64, err := intObj.Int64()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(i64).To(Equal(int64(10)))

				u64, err := intObj.Uint64()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(u64).To(Equal(uint64(10)))

				f, err := intObj.Float64()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(f).To(Equal(float64(10)))

				s, err := intObj.String()
				Expect(err).Should(HaveOccurred())
				Expect(s).ToNot(Equal("10"))

				b, err := intObj.Bytes()
				Expect(err).Should(HaveOccurred())
				Expect(b).To(BeNil())

				bo, err := intObj.Bool()
				Expect(err).Should(HaveOccurred())
				Expect(bo).To(BeFalse())
			})

			By("checking type float", func() {
				floatObj := js.Get("test").Get("float")

				i, err := floatObj.Int()
				Expect(err).Should(HaveOccurred())
				Expect(i).To(Equal(0))

				i64, err := floatObj.Int64()
				Expect(err).Should(HaveOccurred())
				Expect(i64).To(Equal(int64(0)))

				u64, err := floatObj.Uint64()
				Expect(err).Should(HaveOccurred())
				Expect(u64).To(Equal(uint64(0)))

				f, err := floatObj.Float64()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(f).To(Equal(5.150))

				s, err := floatObj.String()
				Expect(err).Should(HaveOccurred())
				Expect(s).To(Equal(""))

				b, err := floatObj.Bytes()
				Expect(err).Should(HaveOccurred())
				Expect(b).To(BeNil())

				bo, err := floatObj.Bool()
				Expect(err).Should(HaveOccurred())
				Expect(bo).To(BeFalse())
			})

			By("checking type string", func() {
				stringObj := js.Get("test").Get("string")

				i, err := stringObj.Int()
				Expect(err).Should(HaveOccurred())
				Expect(i).To(Equal(0))

				i64, err := stringObj.Int64()
				Expect(err).Should(HaveOccurred())
				Expect(i64).To(Equal(int64(0)))

				u64, err := stringObj.Uint64()
				Expect(err).Should(HaveOccurred())
				Expect(u64).To(Equal(uint64(0)))

				f, err := stringObj.Float64()
				Expect(err).Should(HaveOccurred())
				Expect(f).To(Equal(0.0))

				s, err := stringObj.String()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(s).To(Equal("simplejson"))

				b, err := stringObj.Bytes()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(b).To(Equal([]byte("simplejson")))

				bo, err := stringObj.Bool()
				Expect(err).Should(HaveOccurred())
				Expect(bo).To(BeFalse())
			})

			By("checking type boolean", func() {
				boolObj := js.Get("test").Get("bool")

				i, err := boolObj.Int()
				Expect(err).Should(HaveOccurred())
				Expect(i).To(Equal(0))

				i64, err := boolObj.Int64()
				Expect(err).Should(HaveOccurred())
				Expect(i64).To(Equal(int64(0)))

				u64, err := boolObj.Uint64()
				Expect(err).Should(HaveOccurred())
				Expect(u64).To(Equal(uint64(0)))

				f, err := boolObj.Float64()
				Expect(err).Should(HaveOccurred())
				Expect(f).To(Equal(0.0))

				s, err := boolObj.String()
				Expect(err).Should(HaveOccurred())
				Expect(s).To(Equal(""))

				b, err := boolObj.Bytes()
				Expect(err).Should(HaveOccurred())
				Expect(b).To(BeNil())

				bo, err := boolObj.Bool()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(bo).To(BeTrue())
			})
		})

		It("should use Must methods (MustInt, MustFloat64, MustBool, ...)", func() {
			By("using MustInt", func() {
				var value int
				value = js.Get("test").Get("int").MustInt()
				Expect(value).To(Equal(10))

				value = js.Get("test").Get("int").MustInt(5150)
				Expect(value).To(Equal(10))

				value = js.Get("test").Get("missing_int").MustInt()
				Expect(value).To(Equal(0))

				value = js.Get("test").Get("missing_int").MustInt(5150)
				Expect(value).To(Equal(5150))

				toPanic := func() {
					js.MustInt(123, 456)
				}
				Expect(toPanic).To(PanicWith("MustInt() received too many arguments 2"))
			})

			By("using MustFloat64", func() {
				var value float64
				value = js.Get("test").Get("float").MustFloat64()
				Expect(value).To(Equal(5.150))

				value = js.Get("test").Get("float").MustFloat64(5150.0)
				Expect(value).To(Equal(5.150))

				value = js.Get("test").Get("missing_float").MustFloat64()
				Expect(value).To(Equal(float64(0)))

				value = js.Get("test").Get("missing_float").MustFloat64(5150.0)
				Expect(value).To(Equal(5150.0))

				toPanic := func() {
					js.MustFloat64(123.0, 456.0)
				}
				Expect(toPanic).To(PanicWith("MustFloat64() received too many arguments 2"))
			})

			By("using MustBool", func() {
				var value bool
				value = js.Get("test").Get("bool").MustBool()
				Expect(value).To(BeTrue())

				value = js.Get("test").Get("bool").MustBool(false)
				Expect(value).To(BeTrue())

				value = js.Get("test").Get("missing_bool").MustBool()
				Expect(value).To(BeFalse())

				value = js.Get("test").Get("missing_bool").MustBool(true)
				Expect(value).To(BeTrue())

				toPanic := func() {
					js.MustBool(true, false)
				}
				Expect(toPanic).To(PanicWith("MustBool() received too many arguments 2"))
			})

			By("using MustInt64", func() {
				var value int64
				value = js.Get("test").Get("int").MustInt64()
				Expect(value).To(Equal(int64(10)))

				value = js.Get("test").Get("int").MustInt64(5150)
				Expect(value).To(Equal(int64(10)))

				value = js.Get("test").Get("missing_int").MustInt64()
				Expect(value).To(Equal(int64(0)))

				value = js.Get("test").Get("missing_int").MustInt64(5150)
				Expect(value).To(Equal(int64(5150)))

				toPanic := func() {
					js.MustInt64(int64(123), int64(456))
				}
				Expect(toPanic).To(PanicWith("MustInt64() received too many arguments 2"))
			})

			By("using MustUint64", func() {
				var value uint64
				value = js.Get("test").Get("int").MustUint64()
				Expect(value).To(Equal(uint64(10)))

				value = js.Get("test").Get("int").MustUint64(5150)
				Expect(value).To(Equal(uint64(10)))

				value = js.Get("test").Get("missing_int").MustUint64()
				Expect(value).To(Equal(uint64(0)))

				value = js.Get("test").Get("missing_int").MustUint64(5150)
				Expect(value).To(Equal(uint64(5150)))

				toPanic := func() {
					js.MustUint64(uint64(123), uint64(456))
				}
				Expect(toPanic).To(PanicWith("MustUint64() received too many arguments 2"))
			})

			By("using MustString", func() {
				var value string
				value = js.Get("test").Get("string").MustString()
				Expect(value).To(Equal("simplejson"))

				value = js.Get("test").Get("missing_string").MustString("fyea")
				Expect(value).To(Equal("fyea"))

				toPanic := func() {
					js.MustString("", "")
				}
				Expect(toPanic).To(PanicWith("MustString() received too many arguments 2"))
			})

			By("using MustArray", func() {
				var value []any
				value = js.Get("test").Get("arraywithsubs").MustArray()
				Expect(value).To(Equal([]any{map[string]any{"subkeyone": json.Number("1")}, map[string]any{"subkeytwo": json.Number("2"), "subkeythree": json.Number("3")}}))

				value = js.Get("test").Get("missing_array").MustArray()
				Expect(value).To(BeNil())

				value = js.Get("test").Get("missing_array").MustArray([]any{"1", 2, "3"})
				Expect(value).To(Equal([]any{"1", 2, "3"}))

				toPanic := func() {
					js.MustArray([]any{}, []any{})
				}
				Expect(toPanic).To(PanicWith("MustArray() received too many arguments 2"))
			})

			By("using MustStringArray", func() {
				var value []string
				value = js.Get("test").Get("string_array").MustStringArray()
				Expect(value).To(Equal([]string{"asdf", "ghjk", "zxcv"}))

				value = js.Get("test").Get("string_array").MustStringArray([]string{"1", "2", "3"})
				Expect(value).To(Equal([]string{"asdf", "ghjk", "zxcv"}))

				value = js.Get("test").Get("missing_array").MustStringArray([]string{"1", "2", "3"})
				Expect(value).To(Equal([]string{"1", "2", "3"}))

				toPanic := func() {
					js.MustStringArray([]string{""}, []string{""})
				}
				Expect(toPanic).To(PanicWith("MustStringArray() received too many arguments 2"))
			})

			By("using MustMap", func() {
				var value map[string]any
				value = js.Get("test").Get("sub_obj").MustMap()
				Expect(value).To(Equal(map[string]any{"a": json.Number("1")}))

				value = js.Get("test").Get("missing_sub_obj").MustMap()
				Expect(value).To(BeNil())

				value = js.Get("test").Get("missing_sub_obj").MustMap(map[string]any{"found": false})
				Expect(value).To(Equal(map[string]any{"found": false}))

				toPanic := func() {
					js.MustMap(map[string]any{"": any("")}, map[string]any{"": any("")})
				}
				Expect(toPanic).To(PanicWith("MustMap() received too many arguments 2"))
			})
		})

		It("should get StringArray with and without nulls", func() {
			strs, err := js.Get("test").Get("string_array").StringArray()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(strs).To(Equal([]string{"asdf", "ghjk", "zxcv"}))

			strs2, err := js.Get("test").Get("string_array_null").StringArray()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(strs2).To(Equal([]string{"abc", "", "efg"}))
		})

		It("should get values using GetPath", func() {
			gp, _ := js.GetPath("test", "string").String()
			Expect(gp).To(Equal("simplejson"))

			gp2, _ := js.GetPath("test", "int").Int()
			Expect(gp2).To(Equal(10))
		})

		It("should use MustBool and Set/Del", func() {
			Expect(js.Get("test").Get("bool").MustBool()).To(BeTrue())

			js.Set("float2", 300.0)
			Expect(js.Get("float2").MustFloat64()).To(Equal(300.0))

			js.Set("test2", "setTest")
			Expect(js.Get("test2").MustString()).To(Equal("setTest"))

			js.Del("test2")
			Expect(js.Get("test2").MustString()).NotTo(Equal("setTest"))
		})

		It("should Set nested values", func() {
			js.Get("test").Get("sub_obj").Set("a", 2)
			Expect(js.Get("test").Get("sub_obj").Get("a").MustInt()).To(Equal(2))

			js.GetPath("test", "sub_obj").Set("a", 3)
			Expect(js.GetPath("test", "sub_obj", "a").MustInt()).To(Equal(3))
		})
	})

	Context("StdlibInterfaces", func() {
		It("should marshal and unmarshal correctly", func() {
			val := new(struct {
				Name   string `json:"name"`
				Params *Json  `json:"params"`
			})
			val2 := new(struct {
				Name   string `json:"name"`
				Params *Json  `json:"params"`
			})
			raw := `{"name":"myobject","params":{"string":"simplejson"}}`

			Expect(json.Unmarshal([]byte(raw), val)).To(BeNil())

			Expect(val.Name).To(Equal("myobject"))
			Expect(val.Params.data).NotTo(BeNil())
			s, _ := val.Params.Get("string").String()
			Expect(s).To(Equal("simplejson"))

			p, err := json.Marshal(val)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(json.Unmarshal(p, val2)).To(BeNil())
			Expect(val).To(Equal(val2)) // stable
		})

		It("should return error for invalid JSON in UnmarshalJSON", func() {
			j := &Json{}
			err := j.UnmarshalJSON([]byte("{invalid"))
			Expect(err).To(HaveOccurred())
		})

		It("should DeepCopyInto correctly", func() {
			js1 := New()
			err := js1.FromDB(testdata)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(js1).NotTo(BeNil())
			Expect(js1.Get("test").Get("string").MustString()).To(Equal("simplejson"))

			js2 := New()
			js1.DeepCopyInto(js2)
			Expect(js2).NotTo(BeNil())
			Expect(js2.Get("test").Get("string").MustString()).To(Equal("simplejson"))
		})

		It("should DeepCopy correctly", func() {
			js1 := New()
			err := js1.FromDB(testdata)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(js1).NotTo(BeNil())
			Expect(js1.Get("test").Get("string").MustString()).To(Equal("simplejson"))

			js2 := js1.DeepCopy()
			Expect(js2).NotTo(BeNil())
			Expect(js2.Get("test").Get("string").MustString()).To(Equal("simplejson"))

			var js3 *Json
			js4 := js3.DeepCopy()
			Expect(js4).To(BeNil())

		})

		It("should Scan correctly", func() {
			js := New()

			var err error
			err = js.Scan([]byte{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(js.Get("test").Get("string").MustString()).ToNot(Equal("simplejson"))

			err = js.Scan("")
			Expect(err).ShouldNot(HaveOccurred())

			err = js.Scan(testdata)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(js.Get("test").Get("string").MustString()).To(Equal("simplejson"))

			js = New()
			err = js.Scan(string(testdata))
			Expect(err).ShouldNot(HaveOccurred())
			Expect(js.Get("test").Get("string").MustString()).To(Equal("simplejson"))

			js = New()
			err = js.Scan(12345)
			Expect(err).Should(HaveOccurred())
			Expect(js.Get("test").Get("string").MustString()).ToNot(Equal("simplejson"))
		})

		It("should Interface correctly", func() {
			js := New()
			err := js.FromDB(testdata)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(js.Interface()).ToNot(BeNil())
		})
	})

	Context("Maps", func() {
		It("should be able to use Maps", func() {
			js = NewFromAny(nil)
			res, err := js.Map()
			Expect(err).Should(HaveOccurred())
			Expect(res).To(BeNil())

			js.Set("key", "value")
			_, ok := js.CheckGet("key")
			Expect(ok).To(BeFalse())

			Expect(func() {
				NewFromAny([]map[string]any{}).Del("key")
			}).ToNot(Panic())
		})
	})

	Context("Arrays", func() {
		var js *Json
		var err error
		values := []any{"one", "two", "three"}

		BeforeEach(func() {
			js = NewFromAny(values)
			res, err := js.Array()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(res).ShouldNot(BeNil())
		})

		AfterEach(func() {
		})

		It("should be able to get by index on Arrays", func() {
			var value string
			for i := range 3 {
				value, err = js.GetIndex(i).String()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(value).To(Equal(values[i]))
			}

			value, err = js.GetIndex(3).String()
			Expect(err).Should(HaveOccurred())
			Expect(value).To(Equal(""))
		})

		It("should be able to set by index on Arrays", func() {
			var value string
			js.SetIndex(2, any("four"))

			value, err = js.GetIndex(2).String()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(value).To(Equal("four"))

			value, err = js.GetIndex(4).String()
			Expect(err).Should(HaveOccurred())
			Expect(value).To(Equal(""))
		})

		It("should not be able to get result as Array", func() {
			myValues := append(values, true)
			js = NewFromAny(myValues)
			res, err := js.Array()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(res).ShouldNot(BeNil())

			result, err := js.StringArray()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(result).To(BeNil())
		})

		It("should should panic when to many arguments are provided", func() {

		})
	})

	Context("Set", func() {
		It("should set and get a value", func() {
			js, err := NewJson([]byte(`{}`))
			Expect(err).ShouldNot(HaveOccurred())

			js.Set("baz", "bing")

			s, err := js.GetPath("baz").String()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(s).To(Equal("bing"))
		})
	})

	Context("Replace", func() {
		It("should unmarshal and get a value", func() {
			js, err := NewJson([]byte(`{}`))
			Expect(err).ShouldNot(HaveOccurred())

			err = js.UnmarshalJSON([]byte(`{"baz":"bing"}`))
			Expect(err).ShouldNot(HaveOccurred())

			s, err := js.GetPath("baz").String()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(s).To(Equal("bing"))
		})
	})

	Context("SetPath", func() {
		It("should set and get a nested value", func() {
			js, err := NewJson([]byte(`{}`))

			Expect(err).ShouldNot(HaveOccurred())

			js.SetPath([]string{"foo", "bar"}, "baz")

			s, err := js.GetPath("foo", "bar").String()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(s).To(Equal("baz"))
		})

		It("should set and get a nested value on nil value", func() {
			js := NewFromAny(nil)

			Expect(err).ShouldNot(HaveOccurred())

			js.SetPath([]string{"foo", "bar"}, "baz")

			s, err := js.GetPath("foo", "bar").String()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(s).To(Equal("baz"))
		})
	})

	Context("SetPathNoPath", func() {
		It("should set and get values with empty path", func() {
			js, err := NewJson([]byte(`{"some":"data","some_number":1.0,"some_bool":false}`))
			Expect(err).ShouldNot(HaveOccurred())

			f := js.GetPath("some_number").MustFloat64(99.0)
			Expect(f).To(Equal(1.0))

			js.SetPath([]string{}, map[string]any{"foo": "bar"})

			s, err := js.GetPath("foo").String()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(s).To(Equal("bar"))

			f = js.GetPath("some_number").MustFloat64(99.0)
			Expect(f).To(Equal(99.0))
		})
	})

	Context("PathWillAugmentExisting", func() {
		It("should augment existing paths", func() {
			js, err := NewJson([]byte(`{"this":{"a":"aa","b":"bb","c":"cc"}}`))
			Expect(err).ShouldNot(HaveOccurred())

			js.SetPath([]string{"this", "d"}, "dd")

			cases := []struct {
				path    []string
				outcome string
			}{
				{
					path:    []string{"this", "a"},
					outcome: "aa",
				},
				{
					path:    []string{"this", "b"},
					outcome: "bb",
				},
				{
					path:    []string{"this", "c"},
					outcome: "cc",
				},
				{
					path:    []string{"this", "d"},
					outcome: "dd",
				},
			}

			for _, tc := range cases {
				s, err := js.GetPath(tc.path...).String()
				Expect(err).ShouldNot(HaveOccurred())
				Expect(s).To(Equal(tc.outcome))
			}
		})
	})

	Context("PathWillOverwriteExisting", func() {
		It("should overwrite existing path", func() {
			// notice how "a" is 0.1 - but then we'll try to set at path a, foo
			js, err := NewJson([]byte(`{"this":{"a":0.1,"b":"bb","c":"cc"}}`))
			Expect(err).ShouldNot(HaveOccurred())

			js.SetPath([]string{"this", "a", "foo"}, "bar")

			s, err := js.GetPath("this", "a", "foo").String()
			Expect(err).ShouldNot(HaveOccurred())
			Expect(s).To(Equal("bar"))
		})
	})

	Context("MustJson", func() {
		It("should create a MustJson and panic on bad input", func() {
			js := MustJson([]byte(`{"foo": "bar"}`))
			Expect(js.Get("foo").MustString()).To(Equal("bar"))

			failFunc := func() {
				MustJson([]byte(`{`))
			}
			Expect(failFunc).To(PanicWith("could not unmarshal JSON: \"unexpected EOF\""))
		})
	})

	Context("YAML", func() {
		testyaml := []byte(`test:
  string_array: ['asdf', 'ghjk', 'zxcv']
  string_array_null: ['abc', nil, 'efg']
  array: [1, "2", 3]
  arraywithsubs:
  - subkeyone: 1
  - subkeytwo: 2
    subkeythree: 3
  int: 10
  float: 5.150
  string: simplejson
  bool: true
  sub_obj:
  a: 1
  bignum: 9223372036854775807
  uint64: 18446744073709551615`)
		It("should create an instance from YAML", func() {
			By("using an empty object", func() {
				js := New()
				err := yaml.Unmarshal(testyaml, js)
				Expect(err).ShouldNot(HaveOccurred())
			})

			By("using a nil object", func() {
				var js *Json
				shouldPanic := func() {
					err = yaml.Unmarshal(testyaml, js)
					Expect(err).ShouldNot(HaveOccurred())
				}
				Expect(shouldPanic).To(PanicWith("reflect: reflect.Value.Set using unaddressable value"))
			})

			By("using a simple json", func() {
				js := New()
				err := yaml.Unmarshal(testyaml, js)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(js.Get("test").Get("string").MustString()).To(Equal("simplejson"))
			})
		})

		It("should create output YAML from an instance", func(ctx SpecContext) {
			log := logf.FromContext(ctx).WithName("simplejson_test")
			var result []byte
			By("using a simple json", func() {
				js, err := NewJson(testdata)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(js).ToNot(BeNil())

				result, err = yaml.Marshal(js)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(result).ToNot(BeNil())
			})

			By("using an existing object", func() {
				js := NewFromAny(testtype)
				log.V(1).Info("JS: " + fmt.Sprintf("%+v", js))
				Expect(js).ToNot(BeNil())

				value := js.Get("test").Get("string")
				log.V(1).Info("Value: " + fmt.Sprintf("%+v", value))
				Expect(value.MustString()).To(Equal("simplejson"))

				result, err = yaml.Marshal(js)
				Expect(err).ShouldNot(HaveOccurred())
				Expect(result).ToNot(BeNil())
			})
		})

		It("should return error from UnmarshalYAML if unmarshal fails", func() {
			js := &Json{}
			fakeErr := fmt.Errorf("fail")
			err := js.UnmarshalYAML(func(any) error { return fakeErr })
			Expect(err).To(MatchError("fail"))
		})
	})

	Context("NewFromReader", func() {
		It("should parse JSON from a reader and access values correctly", func() {
			buf := bytes.NewBuffer(testdata)
			js, err := NewFromReader(buf)
			Expect(js).NotTo(BeNil())
			Expect(err).To(BeNil())

			arr, _ := js.Get("test").Get("array").Array()
			Expect(arr).NotTo(BeNil())
			for i, v := range arr {
				var iv int
				switch v := v.(type) {
				case json.Number:
					i64, err := v.Int64()
					Expect(err).To(BeNil())
					iv = int(i64)
				case string:
					iv, _ = strconv.Atoi(v)
				}
				Expect(iv).To(Equal(i + 1))
			}

			ma := js.Get("test").Get("array").MustArray()
			Expect(ma).To(Equal([]interface{}{json.Number("1"), "2", json.Number("3")}))

			mm := js.Get("test").Get("arraywithsubs").GetIndex(0).MustMap()
			Expect(mm).To(Equal(map[string]interface{}{"subkeyone": json.Number("1")}))

			n := js.Get("test").Get("bignum").MustInt64()
			Expect(n).To(Equal(int64(9223372036854775807)))
			n2 := js.Get("test").Get("uint64").MustUint64()
			Expect(n2).To(Equal(uint64(18446744073709551615)))
		})

		It("should return error for invalid JSON in NewFromReader", func() {
			r := bytes.NewBufferString("{invalid")
			j, err := NewFromReader(r)
			Expect(err).To(HaveOccurred())
			Expect(j).ToNot(BeNil())
		})
	})

	Context("NewJson", func() {
		It("should parse JSON and access values correctly", func() {
			js, err := NewJson(testdata)
			Expect(js).NotTo(BeNil())
			Expect(err).To(BeNil())

			arr, _ := js.Get("test").Get("array").Array()
			Expect(arr).NotTo(BeNil())
			for i, v := range arr {
				var iv int
				switch v := v.(type) {
				case json.Number:
					i64, err := v.Int64()
					Expect(err).To(BeNil())
					iv = int(i64)
				case string:
					iv, _ = strconv.Atoi(v)
				}
				Expect(iv).To(Equal(i + 1))
			}

			ma := js.Get("test").Get("array").MustArray()
			Expect(ma).To(Equal([]interface{}{json.Number("1"), "2", json.Number("3")}))

			mm := js.Get("test").Get("arraywithsubs").GetIndex(0).MustMap()
			Expect(mm).To(Equal(map[string]interface{}{"subkeyone": json.Number("1")}))

			n := js.Get("test").Get("bignum").MustInt64()
			Expect(n).To(Equal(int64(9223372036854775807)))

			n2 := js.Get("test").Get("uint64").MustUint64()
			Expect(n2).To(Equal(uint64(18446744073709551615)))
		})
	})

	const strNot = " not"

	Context("Float64", func() {
		type testCase struct {
			value     any
			expect    float64
			expectErr bool
		}

		cases := []testCase{
			{json.Number("1.23"), 1.23, false},
			{json.Number("notanumber"), 0, true},
			{float32(2.5), 2.5, false},
			{float64(3.5), 3.5, false},
			{int(4), 4.0, false},
			{int8(5), 5.0, false},
			{int16(6), 6.0, false},
			{int32(7), 7.0, false},
			{int64(8), 8.0, false},
			{uint(9), 9.0, false},
			{uint8(10), 10.0, false},
			{uint16(11), 11.0, false},
			{uint32(12), 12.0, false},
			{uint64(13), 13.0, false},
			{"not-a-number", 0, true},
			{true, 0, true},
			{nil, 0, true},
		}

		for _, c := range cases {
			shouldFail := ""
			if c.expectErr {
				shouldFail = strNot
			}
			It(fmt.Sprintf("should%s handle %T", shouldFail, c.value), func() {
				j := &Json{data: c.value}
				f, err := j.Float64()
				if c.expectErr {
					Expect(err).To(HaveOccurred())
				} else {
					Expect(err).ToNot(HaveOccurred())
					Expect(f).To(Equal(c.expect))
				}
			})
		}
	})

	Context("Int", func() {
		type testCase struct {
			value     any
			expect    int
			expectErr bool
		}

		cases := []testCase{
			{json.Number("42"), 42, false},
			{json.Number("1.23"), 0, true},
			{json.Number("notanumber"), 0, true},
			{float32(2.0), 2, false},
			{float64(3.0), 3, false},
			{int(4), 4, false},
			{int8(5), 5, false},
			{int16(6), 6, false},
			{int32(7), 7, false},
			{int64(8), 8, false},
			{uint(9), 9, false},
			{uint8(10), 10, false},
			{uint16(11), 11, false},
			{uint32(12), 12, false},
			{uint64(13), 13, false},
			{"not-a-number", 0, true},
			{true, 0, true},
			{nil, 0, true},
		}

		for _, c := range cases {
			shouldFail := ""
			if c.expectErr {
				shouldFail = strNot
			}
			It(fmt.Sprintf("should%s handle %T to Int", shouldFail, c.value), func() {
				j := &Json{data: c.value}
				f, err := j.Int()
				if c.expectErr {
					Expect(err).To(HaveOccurred())
				} else {
					Expect(err).ToNot(HaveOccurred())
					Expect(f).To(Equal(c.expect))
				}
			})
		}
	})

	Context("Int64", func() {
		type testCase struct {
			value     any
			expect    int64
			expectErr bool
		}

		cases := []testCase{
			{json.Number("42"), int64(42), false},
			{json.Number("1.23"), int64(0), true},
			{json.Number("notanumber"), int64(0), true},
			{float32(2.0), int64(2), false},
			{float64(3.0), int64(3), false},
			{int(4), int64(4), false},
			{int8(5), int64(5), false},
			{int16(6), int64(6), false},
			{int32(7), int64(7), false},
			{int64(8), int64(8), false},
			{uint(9), int64(9), false},
			{uint8(10), int64(10), false},
			{uint16(11), int64(11), false},
			{uint32(12), int64(12), false},
			{uint64(13), int64(13), false},
			{"not-a-number", int64(0), true},
			{true, int64(0), true},
			{nil, int64(0), true},
		}

		for _, c := range cases {
			shouldFail := ""
			if c.expectErr {
				shouldFail = strNot
			}
			It(fmt.Sprintf("should%s handle %T to Int64", shouldFail, c.value), func() {
				j := &Json{data: c.value}
				f, err := j.Int64()
				if c.expectErr {
					Expect(err).To(HaveOccurred())
				} else {
					Expect(err).ToNot(HaveOccurred())
					Expect(f).To(Equal(c.expect))
				}
			})
		}
	})

	Context("Uint64", func() {
		type testCase struct {
			value     any
			expect    uint64
			expectErr bool
		}

		cases := []testCase{
			{json.Number("42"), uint64(42), false},
			{json.Number("1.23"), uint64(0), true},
			{json.Number("-1"), uint64(0), true},
			{json.Number("notanumber"), uint64(0), true},
			{float32(2.0), uint64(2), false},
			{float64(3.0), uint64(3), false},
			{int(4), uint64(4), false},
			{int8(5), uint64(5), false},
			{int16(6), uint64(6), false},
			{int32(7), uint64(7), false},
			{int64(8), uint64(8), false},
			{uint(9), uint64(9), false},
			{uint8(10), uint64(10), false},
			{uint16(11), uint64(11), false},
			{uint32(12), uint64(12), false},
			{uint64(13), uint64(13), false},
			{"not-a-number", uint64(0), true},
			{true, uint64(0), true},
			{nil, uint64(0), true},
		}

		for _, c := range cases {
			shouldFail := ""
			if c.expectErr {
				shouldFail = strNot
			}
			It(fmt.Sprintf("should%s handle %T to Uint64", shouldFail, c.value), func() {
				j := &Json{data: c.value}
				f, err := j.Uint64()
				if c.expectErr {
					Expect(err).To(HaveOccurred())
				} else {
					Expect(err).ToNot(HaveOccurred())
					Expect(f).To(Equal(c.expect))
				}
			})
		}
	})
})
