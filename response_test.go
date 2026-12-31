package httpmock_test

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maxatome/go-testdeep/td"

	"github.com/jarcoal/httpmock"
	"github.com/jarcoal/httpmock/internal"
)

func TestResponderFromResponse(t *testing.T) {
	assert, require := td.AssertRequire(t)

	responder := httpmock.ResponderFromResponse(httpmock.NewStringResponse(200, "hello world"))

	req, err := http.NewRequest(http.MethodGet, testURL, nil)
	require.CmpNoError(err)

	response1, err := responder(req)
	require.CmpNoError(err)

	testURLWithQuery := testURL + "?a=1"
	req, err = http.NewRequest(http.MethodGet, testURLWithQuery, nil)
	require.CmpNoError(err)

	response2, err := responder(req)
	require.CmpNoError(err)

	// Body should be the same for both responses
	assertBody(assert, response1, "hello world")
	assertBody(assert, response2, "hello world")

	// Request should be non-nil and different for each response
	require.NotNil(response1.Request)
	assert.String(response1.Request.URL, testURL)

	require.NotNil(response2.Request)
	assert.String(response2.Request.URL, testURLWithQuery)
}

func TestResponderFromResponses(t *testing.T) {
	assert, require := td.AssertRequire(t)

	jsonResponse, err := httpmock.NewJsonResponse(200, map[string]string{"test": "toto"})
	require.CmpNoError(err)

	responder := httpmock.ResponderFromMultipleResponses(
		[]*http.Response{
			jsonResponse,
			httpmock.NewStringResponse(200, "hello world"),
		},
	)

	req, err := http.NewRequest(http.MethodGet, testURL, nil)
	require.CmpNoError(err)

	response1, err := responder(req)
	require.CmpNoError(err)

	testURLWithQuery := testURL + "?a=1"
	req, err = http.NewRequest(http.MethodGet, testURLWithQuery, nil)
	require.CmpNoError(err)

	response2, err := responder(req)
	require.CmpNoError(err)

	// Body should be the same for both responses
	assertBody(assert, response1, `{"test":"toto"}`)
	assertBody(assert, response2, "hello world")

	// Request should be non-nil and different for each response
	require.NotNil(response1.Request)
	assert.String(response1.Request.URL, testURL)

	require.NotNil(response2.Request)
	assert.String(response2.Request.URL, testURLWithQuery)

	// ensure we can't call the responder more than the number of responses it embeds
	_, err = responder(req)
	assert.String(err, "not enough responses provided: responder called 3 time(s) but 2 response(s) provided")

	// fn usage
	responder = httpmock.ResponderFromMultipleResponses([]*http.Response{}, func(args ...interface{}) {})
	_, err = responder(req)
	assert.String(err, "not enough responses provided: responder called 1 time(s) but 0 response(s) provided")
	if assert.Isa(err, internal.StackTracer{}) {
		assert.NotNil(err.(internal.StackTracer).CustomFn)
	}
}

func TestResponderResponseHeaders(t *testing.T) {
	assert := td.Assert(t)

	for _, multiple := range []bool{false, true} {
		assert.RunAssertRequire(fmt.Sprintf("multiple=%t", multiple), func(assert, require *td.T) {
			orig := &http.Response{
				Header:  http.Header{"X-Header": {"original"}},
				Trailer: http.Header{"X-Trailer": {"original"}},
			}
			responder := httpmock.ResponderFromResponse(orig)
			if multiple {
				responder = httpmock.ResponderFromMultipleResponses([]*http.Response{orig, orig})
			}

			first, err := responder(&http.Request{})
			require.CmpNoError(err)
			first.Header["X-Header"][0] = "changed"
			first.Trailer["X-Trailer"][0] = "changed"
			first.Header.Set("Extra", "added")
			first.Trailer.Set("Extra", "added")

			second, err := responder(&http.Request{})
			require.CmpNoError(err)
			for _, resp := range []*http.Response{orig, second} {
				assert.Cmp(resp.Header, http.Header{"X-Header": {"original"}})
				assert.Cmp(resp.Trailer, http.Header{"X-Trailer": {"original"}})
			}
		})
	}
}

func TestNewNotFoundResponder(t *testing.T) {
	assert, require := td.AssertRequire(t)

	responder := httpmock.NewNotFoundResponder(func(args ...interface{}) {})

	req, err := http.NewRequest("GET", "http://foo.bar/path", nil)
	require.CmpNoError(err)

	const title = "Responder not found for GET http://foo.bar/path"

	resp, err := responder(req)
	assert.Nil(resp)
	assert.String(err, title)
	if assert.Isa(err, internal.StackTracer{}) {
		assert.NotNil(err.(internal.StackTracer).CustomFn)
	}

	// nil fn
	responder = httpmock.NewNotFoundResponder(nil)

	resp, err = responder(req)
	assert.Nil(resp)
	assert.String(err, title)
	if assert.Isa(err, internal.StackTracer{}) {
		assert.Nil(err.(internal.StackTracer).CustomFn)
	}
}

func TestNewStringResponse(t *testing.T) {
	assert, require := td.AssertRequire(t)

	const (
		body   = "hello world"
		status = 200
	)
	response := httpmock.NewStringResponse(status, body)

	data, err := io.ReadAll(response.Body)
	require.CmpNoError(err)

	assert.String(data, body)
	assert.Cmp(response.StatusCode, status)
}

func TestNewBytesResponse(t *testing.T) {
	assert, require := td.AssertRequire(t)

	const (
		body   = "hello world"
		status = 200
	)
	response := httpmock.NewBytesResponse(status, []byte(body))

	data, err := io.ReadAll(response.Body)
	require.CmpNoError(err)

	assert.String(data, body)
	assert.Cmp(response.StatusCode, status)
}

func TestNewJsonResponse(t *testing.T) {
	assert := td.Assert(t)

	type schema struct {
		Hello string `json:"hello"`
	}

	dir := assert.TempDir()
	fileName := filepath.Join(dir, "ok.json")
	writeFile(assert, fileName, []byte(`{ "test": true }`))

	for i, test := range []struct {
		body     interface{}
		expected string
	}{
		{body: &schema{"world"}, expected: `{"hello":"world"}`},
		{body: httpmock.File(fileName), expected: `{"test":true}`},
	} {
		assert.Run(fmt.Sprintf("#%d", i), func(assert *td.T) {
			response, err := httpmock.NewJsonResponse(200, test.body)
			if !assert.CmpNoError(err) {
				return
			}
			assert.Cmp(response.StatusCode, 200)
			assert.Cmp(response.Header.Get("Content-Type"), "application/json")
			assertBody(assert, response, test.expected)
		})
	}

	// Error case
	response, err := httpmock.NewJsonResponse(200, func() {})
	assert.CmpError(err)
	assert.Nil(response)
}

func TestNewJsonResponseOrPanic(t *testing.T) {
	assert := td.Assert(t)

	type schema struct {
		Hello string `json:"hello"`
	}

	dir := assert.TempDir()
	fileName := filepath.Join(dir, "ok.json")
	writeFile(assert, fileName, []byte(`{ "test": true }`))

	for i, test := range []struct {
		body     interface{}
		expected string
	}{
		{body: &schema{"world"}, expected: `{"hello":"world"}`},
		{body: httpmock.File(fileName), expected: `{"test":true}`},
	} {
		assert.Run(fmt.Sprintf("#%d", i), func(assert *td.T) {
			assert.CmpNotPanic(func() {
				response := httpmock.NewJsonResponseOrPanic(200, test.body)
				assert.Cmp(response.StatusCode, 200)
				assert.Cmp(response.Header.Get("Content-Type"), "application/json")
				assertBody(assert, response, test.expected)
			})
		})
	}

	// Error case
	assert.CmpPanic(
		func() { httpmock.NewJsonResponseOrPanic(200, func() {}) },
		td.Contains("json: unsupported type"))
}

func checkResponder(assert *td.T, r httpmock.Responder, expectedStatus int, expectedBody string) {
	assert.Helper()

	req, err := http.NewRequest(http.MethodGet, "/foo", nil)
	assert.FailureIsFatal().CmpNoError(err)

	resp, err := r(req)
	if !assert.CmpNoError(err, "Responder returned no error") {
		return
	}

	if !assert.NotNil(resp, "Responder returned a non-nil response") {
		return
	}

	assert.Cmp(resp.StatusCode, expectedStatus, "Status code is OK")
	assertBody(assert, resp, expectedBody)
}

func TestNewJsonResponder(t *testing.T) {
	assert := td.Assert(t)

	assert.Run("OK", func(assert *td.T) {
		r, err := httpmock.NewJsonResponder(200, map[string]int{"foo": 42})
		if assert.CmpNoError(err) {
			checkResponder(assert, r, 200, `{"foo":42}`)
		}
	})

	assert.Run("OK file", func(assert *td.T) {
		dir := assert.TempDir()
		fileName := filepath.Join(dir, "ok.json")
		writeFile(assert, fileName, []byte(`{  "foo"  :  42  }`))

		r, err := httpmock.NewJsonResponder(200, httpmock.File(fileName))
		if assert.CmpNoError(err) {
			checkResponder(assert, r, 200, `{"foo":42}`)
		}
	})

	assert.Run("Error", func(assert *td.T) {
		r, err := httpmock.NewJsonResponder(200, func() {})
		assert.CmpError(err)
		assert.Nil(r)
	})

	assert.Run("OK don't panic", func(assert *td.T) {
		assert.CmpNotPanic(
			func() {
				r := httpmock.NewJsonResponderOrPanic(200, map[string]int{"foo": 42})
				checkResponder(assert, r, 200, `{"foo":42}`)
			})
	})

	assert.Run("Panic", func(assert *td.T) {
		assert.CmpPanic(
			func() { httpmock.NewJsonResponderOrPanic(200, func() {}) },
			td.Ignore())
	})
}

type schemaXML struct {
	Hello string `xml:"hello"`
}

func TestNewXmlResponse(t *testing.T) {
	assert := td.Assert(t)

	body := &schemaXML{"world"}

	b, err := xml.Marshal(body)
	if err != nil {
		t.Fatalf("Cannot xml.Marshal expected body: %s", err)
	}
	expectedBody := string(b)

	dir := assert.TempDir()
	fileName := filepath.Join(dir, "ok.xml")
	writeFile(assert, fileName, b)

	for i, test := range []struct {
		body     interface{}
		expected string
	}{
		{body: body, expected: expectedBody},
		{body: httpmock.File(fileName), expected: expectedBody},
	} {
		assert.Run(fmt.Sprintf("#%d", i), func(assert *td.T) {
			response, err := httpmock.NewXmlResponse(200, test.body)
			if !assert.CmpNoError(err) {
				return
			}
			assert.Cmp(response.StatusCode, 200)
			assert.Cmp(response.Header.Get("Content-Type"), "application/xml")
			assertBody(assert, response, test.expected)
		})
	}

	// Error case
	response, err := httpmock.NewXmlResponse(200, func() {})
	assert.CmpError(err)
	assert.Nil(response)
}

func TestNewXmlResponder(t *testing.T) {
	assert, require := td.AssertRequire(t)

	body := &schemaXML{"world"}

	b, err := xml.Marshal(body)
	require.CmpNoError(err)
	expectedBody := string(b)

	assert.Run("OK", func(assert *td.T) {
		r, err := httpmock.NewXmlResponder(200, body)
		if assert.CmpNoError(err) {
			checkResponder(assert, r, 200, expectedBody)
		}
	})

	assert.Run("OK file", func(assert *td.T) {
		dir := assert.TempDir()
		fileName := filepath.Join(dir, "ok.xml")
		writeFile(assert, fileName, b)

		r, err := httpmock.NewXmlResponder(200, httpmock.File(fileName))
		if assert.CmpNoError(err) {
			checkResponder(assert, r, 200, expectedBody)
		}
	})

	assert.Run("Error", func(assert *td.T) {
		r, err := httpmock.NewXmlResponder(200, func() {})
		assert.CmpError(err)
		assert.Nil(r)
	})

	assert.Run("OK don't panic", func(assert *td.T) {
		assert.CmpNotPanic(
			func() {
				r := httpmock.NewXmlResponderOrPanic(200, body)
				checkResponder(assert, r, 200, expectedBody)
			})
	})

	assert.Run("Panic", func(assert *td.T) {
		assert.CmpPanic(
			func() { httpmock.NewXmlResponderOrPanic(200, func() {}) },
			td.Ignore())
	})
}

func TestNewErrorResponder(t *testing.T) {
	assert, require := td.AssertRequire(t)

	origError := errors.New("oh no")
	responder := httpmock.NewErrorResponder(origError)

	req, err := http.NewRequest(http.MethodGet, testURL, nil)
	require.CmpNoError(err)

	response, err := responder(req)
	assert.Cmp(err, origError)
	assert.Nil(response)
}

func TestResponseBody(t *testing.T) {
	assert := td.Assert(t)

	const (
		body   = "hello world"
		status = 200
	)

	assert.Run("http.Response", func(assert *td.T) {
		for i, response := range []*http.Response{
			httpmock.NewBytesResponse(status, []byte(body)),
			httpmock.NewStringResponse(status, body),
		} {
			assert.Run(fmt.Sprintf("resp #%d", i), func(assert *td.T) {
				assertBody(assert, response, body)

				assert.Cmp(response.StatusCode, status)

				var buf [1]byte
				_, err := response.Body.Read(buf[:])
				assert.Cmp(err, io.EOF)
			})
		}
	})

	assert.Run("Responder", func(assert *td.T) {
		for i, responder := range []httpmock.Responder{
			httpmock.NewBytesResponder(200, []byte(body)),
			httpmock.NewStringResponder(200, body),
		} {
			assert.Run(fmt.Sprintf("resp #%d", i), func(assert *td.T) {
				req, _ := http.NewRequest("GET", "http://foo.bar", nil)
				response, err := responder(req)
				if !assert.CmpNoError(err) {
					return
				}

				assertBody(assert, response, body)

				var buf [1]byte
				_, err = response.Body.Read(buf[:])
				assert.Cmp(err, io.EOF)
			})
		}
	})
}

func TestResponder(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://foo.bar", nil)
	td.Require(t).CmpNoError(err)

	resp := &http.Response{}

	chk := func(r httpmock.Responder, expectedResp *http.Response, expectedErr string) {
		t.Helper()
		gotResp, gotErr := r(req)
		td.CmpShallow(t, gotResp, expectedResp)
		var gotErrStr string
		if gotErr != nil {
			gotErrStr = gotErr.Error()
		}
		td.Cmp(t, gotErrStr, expectedErr)
	}
	called := false
	chkNotCalled := func() {
		if called {
			t.Helper()
			t.Errorf("Original responder should not be called")
			called = false
		}
	}
	chkCalled := func() {
		if !called {
			t.Helper()
			t.Errorf("Original responder should be called")
		}
		called = false
	}

	r := httpmock.Responder(func(*http.Request) (*http.Response, error) {
		called = true
		return resp, nil
	})
	chk(r, resp, "")
	chkCalled()

	//
	// Once
	ro := r.Once()
	chk(ro, resp, "")
	chkCalled()

	chk(ro, nil, "Responder not found for GET http://foo.bar (coz Once and already called 2 times)")
	chkNotCalled()

	chk(ro, nil, "Responder not found for GET http://foo.bar (coz Once and already called 3 times)")
	chkNotCalled()

	ro = r.Once(func(args ...interface{}) {})
	chk(ro, resp, "")
	chkCalled()

	chk(ro, nil, "Responder not found for GET http://foo.bar (coz Once and already called 2 times)")
	chkNotCalled()

	//
	// Times
	rt := r.Times(2)
	chk(rt, resp, "")
	chkCalled()

	chk(rt, resp, "")
	chkCalled()

	chk(rt, nil, "Responder not found for GET http://foo.bar (coz Times and already called 3 times)")
	chkNotCalled()

	chk(rt, nil, "Responder not found for GET http://foo.bar (coz Times and already called 4 times)")
	chkNotCalled()

	rt = r.Times(1, func(args ...interface{}) {})
	chk(rt, resp, "")
	chkCalled()

	chk(rt, nil, "Responder not found for GET http://foo.bar (coz Times and already called 2 times)")
	chkNotCalled()

	//
	// Trace
	rt = r.Trace(func(args ...interface{}) {})
	chk(rt, resp, "")
	chkCalled()

	chk(rt, resp, "")
	chkCalled()

	//
	// Delay
	rt = r.Delay(100 * time.Millisecond)
	before := time.Now()
	chk(rt, resp, "")
	duration := time.Since(before)
	chkCalled()
	td.Cmp(t, duration, td.Gte(100*time.Millisecond), "Responder is delayed")

	//
	// interrupted Delay
	ctx, cancel := context.WithCancel(context.Background())
	req = req.WithContext(ctx)
	rt = r.Delay(5 * time.Second)
	before = time.Now()
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	chk(rt, nil, "context canceled")
	duration = time.Since(before)
	chkNotCalled()
	td.Cmp(t, duration, td.Between(100*time.Millisecond, 200*time.Millisecond),
		"Responder is delayed but interrupted")
}

func TestResponder_Then(t *testing.T) {
	assert, require := td.AssertRequire(t)

	req, err := http.NewRequest(http.MethodGet, "http://foo.bar", nil)
	require.CmpNoError(err)

	//
	// Then
	var stack string
	newResponder := func(level string) httpmock.Responder {
		return func(*http.Request) (*http.Response, error) {
			stack += level
			return httpmock.NewStringResponse(200, level), nil
		}
	}
	var rt httpmock.Responder
	chk := func(assert *td.T, expectedLevel, expectedStack string) {
		assert.Helper()
		resp, err := rt(req)
		if !assert.CmpNoError(err, "Responder call") {
			return
		}
		b, err := io.ReadAll(resp.Body)
		if !assert.CmpNoError(err, "Read response") {
			return
		}
		assert.String(b, expectedLevel)
		assert.Cmp(stack, expectedStack)
	}

	A, B, C := newResponder("A"), newResponder("B"), newResponder("C")
	D, E, F := newResponder("D"), newResponder("E"), newResponder("F")

	assert.Run("simple", func(assert *td.T) {
		// (r=A,then=B)
		rt = A.Then(B)

		chk(assert, "A", "A")
		chk(assert, "B", "AB")
		chk(assert, "B", "ABB")
		chk(assert, "B", "ABBB")
	})

	stack = ""

	assert.Run("simple chained", func(assert *td.T) {
		//             (r=A,then=B)
		//          (r=↑,then=C)
		//       (r=↑,then=D)
		//    (r=↑,then=E)
		// (r=↑,then=F)
		rt = A.Then(B).
			Then(C).
			Then(D).
			Then(E).
			Then(F)

		chk(assert, "A", "A")
		chk(assert, "B", "AB")
		chk(assert, "C", "ABC")
		chk(assert, "D", "ABCD")
		chk(assert, "E", "ABCDE")
		chk(assert, "F", "ABCDEF")
		chk(assert, "F", "ABCDEFF")
		chk(assert, "F", "ABCDEFFF")
	})

	stack = ""

	assert.Run("Then Responder as Then param", func(assert *td.T) {
		assert.CmpPanic(
			func() { A.Then(B.Then(C)) },
			"Then() does not accept another Then() Responder as parameter")
	})
}

func TestResponder_SetContentLength(t *testing.T) {
	assert, require := td.AssertRequire(t)

	req, err := http.NewRequest(http.MethodGet, "http://foo.bar", nil)
	require.CmpNoError(err)

	testCases := []struct {
		name   string
		r      httpmock.Responder
		expLen int
	}{
		{
			name: "nil body",
			r: httpmock.ResponderFromResponse(&http.Response{
				StatusCode:    200,
				ContentLength: -1,
			}),
			expLen: 0,
		},
		{
			name: "http.NoBody",
			r: httpmock.ResponderFromResponse(&http.Response{
				Body:          http.NoBody,
				StatusCode:    200,
				ContentLength: -1,
			}),
			expLen: 0,
		},
		{
			name:   "string",
			r:      httpmock.NewStringResponder(200, "BODY"),
			expLen: 4,
		},
		{
			name:   "bytes",
			r:      httpmock.NewBytesResponder(200, []byte("BODY")),
			expLen: 4,
		},
		{
			name: "from response OK",
			r: httpmock.ResponderFromResponse(&http.Response{
				Body:          httpmock.NewRespBodyFromString("BODY"),
				StatusCode:    200,
				ContentLength: -1,
			}),
			expLen: 4,
		},
		{
			name: "custom without Len",
			r: func(req *http.Request) (*http.Response, error) {
				return &http.Response{
					Body:          io.NopCloser(strings.NewReader("BODY")),
					StatusCode:    200,
					ContentLength: -1,
				}, nil
			},
			expLen: 4,
		},
	}
	for _, tc := range testCases {
		assert.Run(tc.name, func(assert *td.T) {
			sclr := tc.r.SetContentLength()

			for i := 1; i <= 3; i++ {
				assert.RunAssertRequire(fmt.Sprintf("#%d", i), func(assert, require *td.T) {
					resp, err := sclr(req)
					require.CmpNoError(err)
					assert.CmpLax(resp.ContentLength, tc.expLen)
					assert.Cmp(resp.Header.Get("Content-Length"), strconv.Itoa(tc.expLen))
				})
			}
		})
	}

	assert.Run("error", func(assert *td.T) {
		resp, err := httpmock.NewErrorResponder(errors.New("an error occurred")).
			SetContentLength()(req)
		assert.Nil(resp)
		assert.String(err, "an error occurred")
	})
}

func TestResponder_HeaderAddSet(t *testing.T) {
	assert, require := td.AssertRequire(t)

	req, err := http.NewRequest(http.MethodGet, "http://foo.bar", nil)
	require.CmpNoError(err)

	orig := httpmock.NewStringResponder(200, "body")
	origNilHeader := httpmock.ResponderFromResponse(&http.Response{
		Status:        "200 OK",
		StatusCode:    200,
		Body:          httpmock.NewRespBodyFromString("body"),
		ContentLength: -1,
	})

	// until go1.17, http.Header cannot contain nil values after a Header.Clone()
	clonedNil := http.Header{"Nil": nil}.Clone()["Nil"]

	testCases := []struct {
		name string
		orig httpmock.Responder
	}{
		{name: "orig", orig: orig},
		{name: "nil header", orig: origNilHeader},
	}
	assert.RunAssertRequire("HeaderAdd", func(assert, require *td.T) {
		for _, tc := range testCases {
			assert.RunAssertRequire(tc.name, func(assert, require *td.T) {
				r := tc.orig.HeaderAdd(http.Header{"foo": {"bar"}, "nil": nil})
				resp, err := r(req)
				require.CmpNoError(err)
				assert.Cmp(resp.Header, http.Header{"Foo": {"bar"}, "Nil": nil})

				r = r.HeaderAdd(http.Header{"foo": {"zip"}, "test": {"pipo"}})
				resp, err = r(req)
				require.CmpNoError(err)
				assert.Cmp(resp.Header, http.Header{"Foo": {"bar", "zip"}, "Test": {"pipo"}, "Nil": clonedNil})
			})
		}

		resp, err := orig(req)
		require.CmpNoError(err)
		assert.Empty(resp.Header)
	})

	assert.RunAssertRequire("HeaderSet", func(assert, require *td.T) {
		for _, tc := range testCases {
			assert.RunAssertRequire(tc.name, func(assert, require *td.T) {
				r := tc.orig.HeaderSet(http.Header{"foo": {"bar"}, "nil": nil})
				resp, err := r(req)
				require.CmpNoError(err)
				assert.Cmp(resp.Header, http.Header{"Foo": {"bar"}, "Nil": nil})

				r = r.HeaderSet(http.Header{"foo": {"zip"}, "test": {"pipo"}})
				resp, err = r(req)
				require.CmpNoError(err)
				assert.Cmp(resp.Header, http.Header{"Foo": {"zip"}, "Test": {"pipo"}, "Nil": clonedNil})
			})
		}

		resp, err := orig(req)
		require.CmpNoError(err)
		assert.Empty(resp.Header)
	})

	assert.Run("error", func(assert *td.T) {
		origErr := httpmock.NewErrorResponder(errors.New("an error occurred"))

		assert.Run("HeaderAdd", func(assert *td.T) {
			r := origErr.HeaderAdd(http.Header{"foo": {"bar"}})
			resp, err := r(req)
			assert.Nil(resp)
			assert.String(err, "an error occurred")
		})

		assert.Run("HeaderSet", func(assert *td.T) {
			r := origErr.HeaderSet(http.Header{"foo": {"bar"}})
			resp, err := r(req)
			assert.Nil(resp)
			assert.String(err, "an error occurred")
		})
	})
}

func TestParallelResponder(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "http://foo.bar", nil)
	td.Require(t).CmpNoError(err)

	body := strings.Repeat("ABC-", 1000)

	for ir, r := range []httpmock.Responder{
		httpmock.NewStringResponder(200, body),
		httpmock.NewBytesResponder(200, []byte(body)),
	} {
		var wg sync.WaitGroup
		for n := 0; n < 100; n++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				resp, _ := r(req)
				b, err := io.ReadAll(resp.Body)
				td.CmpNoError(t, err, "resp #%d", ir)
				td.CmpLen(t, b, 4000, "resp #%d", ir)
				td.CmpHasPrefix(t, b, "ABC-", "resp #%d", ir)
			}()
		}
		wg.Wait()
	}
}

func TestParallelLimitedResponder(t *testing.T) {
	for _, test := range []struct {
		name  string
		limit int
		wrap  func(httpmock.Responder) httpmock.Responder
	}{
		{"Once", 1, func(r httpmock.Responder) httpmock.Responder { return r.Once() }},
		{"Times", 25, func(r httpmock.Responder) httpmock.Responder { return r.Times(25) }},
		{"TimesZero", 0, func(r httpmock.Responder) httpmock.Responder { return r.Times(0) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, viaTransport := range []bool{false, true} {
				t.Run(fmt.Sprintf("transport=%t", viaTransport), func(t *testing.T) {
					assert, require := td.AssertRequire(t)
					req, err := http.NewRequest(http.MethodGet, "http://foo.bar", nil)
					require.CmpNoError(err)
					responder := test.wrap(httpmock.NewStringResponder(200, "ok"))
					call := responder
					if viaTransport {
						transport := httpmock.NewMockTransport()
						transport.RegisterResponder(http.MethodGet, req.URL.String(), responder)
						call = transport.RoundTrip
					}

					const calls = 128
					responses := make([]*http.Response, calls)
					errors := make([]error, calls)
					start := make(chan struct{})
					var wg sync.WaitGroup
					for i := 0; i < calls; i++ {
						wg.Add(1)
						go func(i int) {
							defer wg.Done()
							<-start
							responses[i], errors[i] = call(req)
						}(i)
					}
					close(start)
					wg.Wait()

					successes := 0
					counts := make(map[string]int)
					for i, err := range errors {
						if err == nil {
							successes++
							if assert.NotNil(responses[i]) {
								assert.Cmp(responses[i].StatusCode, 200)
								assertBody(assert, responses[i], "ok")
								assert.CmpNoError(responses[i].Body.Close())
							}
						} else {
							assert.Nil(responses[i])
							counts[err.Error()]++
						}
					}
					assert.Cmp(successes, test.limit)
					assert.Cmp(len(counts), calls-test.limit)
					name := test.name
					if name == "TimesZero" {
						name = "Times"
					}
					for count := test.limit + 1; count <= calls; count++ {
						message := fmt.Sprintf("Responder not found for GET http://foo.bar (coz %s and already called %d times)", name, count)
						assert.Cmp(counts[message], 1)
					}
				})
			}
		})
	}
}

func TestLimitedResponderAllowsOverlappingCalls(t *testing.T) {
	const count = 2

	assert, require := td.AssertRequire(t)
	req, err := http.NewRequest(http.MethodGet, "http://foo.bar", nil)
	require.CmpNoError(err)

	entered := make(chan struct{}, count)
	release := make(chan struct{})
	responder := httpmock.Responder(func(req *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		<-release
		return httpmock.NewStringResponse(200, "ok"), nil
	}).Times(count)
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := responder(req)
			assert.CmpNoError(err)
			if assert.NotNil(resp) {
				assert.CmpNoError(resp.Body.Close())
			}
		}()
	}

	for i := 0; i < count; i++ {
		td.Cmp(t, entered, td.Recv(struct{}{}, 2*time.Second))
	}
	close(release)
	wg.Wait()
}

func TestTracedResponderComposesWithHeaderAndContentLength(t *testing.T) {
	assert, require := td.AssertRequire(t)
	req, err := http.NewRequest(http.MethodGet, testURL, nil)
	require.CmpNoError(err)

	for i, responder := range []httpmock.Responder{
		httpmock.NewStringResponder(200, "hello").
			Trace(func(args ...interface{}) {}).
			HeaderSet(http.Header{"X-Test": {"yes"}}),
		httpmock.NewStringResponder(200, "hello").
			Trace(func(args ...interface{}) {}).
			HeaderAdd(http.Header{"X-Test": {"yes"}}),
		httpmock.NewStringResponder(200, "hello").
			Trace(func(args ...interface{}) {}).
			SetContentLength(),
	} {
		resp, err := responder(req)
		require.NotNil(resp)
		// The Trace sentinel must survive so the transport can log the
		// call, but it must not be mistaken for a real error.
		if assert.Isa(err, internal.StackTracer{}) {
			assert.Nil(err.(internal.StackTracer).Err)
			assert.NotNil(err.(internal.StackTracer).CustomFn)
		}
		if resp.Header.Get("X-Test") != "" {
			assert.Cmp(resp.Header.Get("X-Test"), "yes")
		}
		if i == 2 {
			assert.Cmp(resp.ContentLength, int64(5))
			assert.Cmp(resp.Header.Get("Content-Length"), "5")
		}
	}
}
