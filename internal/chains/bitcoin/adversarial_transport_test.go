package bitcoin

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/chainutil"
)

type bitcoinRoundTrip func(*http.Request) (*http.Response, error)

func (f bitcoinRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func bitcoinResponse(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}
}
func bitcoinHTTPOverride(f *esploraFixture, read func(*http.Request) (int, string, bool)) {
	f.a.client.HTTP.Transport = bitcoinRoundTrip(func(r *http.Request) (*http.Response, error) {
		if status, body, ok := read(r); ok {
			return bitcoinResponse(r, status, body), nil
		}
		return http.DefaultTransport.RoundTrip(r)
	})
}

func TestBitcoinEndpointAndNetworkDescriptorsNeverEnableForeignHTTP(t *testing.T) {
	a := New()
	for _, network := range a.Networks() {
		if network.Family != "bitcoin" || len(network.Assets) != 1 || network.Assets[0].Decimals != 8 || network.Assets[0].Symbol != "BTC" || network.ChainID == "" || network.Testnet != (network.ID == "bitcoin-testnet") {
			t.Fatal("network descriptor lost exact native or genesis identity", network)
		}
	}
	for _, endpoint := range []string{"http://remote.invalid", "https://user:secret@remote.invalid", "https://remote.invalid?query=1", "https://remote.invalid/#fragment", ":bad"} {
		if _, err := NewWithEndpoints(map[string]string{"bitcoin-mainnet": endpoint}); err == nil {
			t.Fatal("unsafe endpoint accepted", endpoint)
		}
	}
	if err := a.SetEndpoint("foreign", "https://valid.invalid"); err == nil {
		t.Fatal("foreign chain acquired an endpoint")
	}
	requests := 0
	a.client.HTTP.Transport = bitcoinRoundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		return bitcoinResponse(r, 200, "unexpected"), nil
	})
	for _, tc := range []struct{ network, method, path string }{{"foreign", "GET", "/tx"}, {"bitcoin-mainnet", "GET", "no-leading-slash"}, {"bitcoin-mainnet", "GET", "/tx?token=secret"}, {"bitcoin-mainnet", "GET", "/tx#fragment"}, {"bitcoin-mainnet", "GET", "/tx\r\nHeader: value"}, {"bitcoin-mainnet", "bad\nmethod", "/tx"}} {
		if _, err := a.request(context.Background(), tc.network, tc.method, tc.path, nil); err == nil {
			t.Fatal("invalid internal request crossed endpoint guard", tc)
		}
	}
	if requests != 0 {
		t.Fatal("invalid requests reached transport", requests)
	}
}

func TestBitcoinTransportFailuresRemainBoundedTypedAndNeverEchoResponse(t *testing.T) {
	for _, mode := range []string{"unavailable", "cancelled", "oversized", "body-read-failure", "http-rejection", "invalid-json", "wrong-json-type"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			ctx := context.Background()
			if mode == "cancelled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			f.a.client.HTTP.Transport = bitcoinRoundTrip(func(r *http.Request) (*http.Response, error) {
				switch mode {
				case "unavailable":
					return nil, errors.New("synthetic URL with private-token-material")
				case "cancelled":
					return nil, context.Canceled
				case "oversized":
					return bitcoinResponse(r, 200, strings.Repeat("x", (2<<20)+1)), nil
				case "body-read-failure":
					response := bitcoinResponse(r, 200, "")
					response.Body = errorBitcoinBody{}
					return response, nil
				case "http-rejection":
					return bitcoinResponse(r, 503, "private-provider-response"), nil
				case "invalid-json":
					return bitcoinResponse(r, 200, `{"6":1,"6":2}`), nil
				default:
					return bitcoinResponse(r, 200, `[1,2]`), nil
				}
			})
			var err error
			if mode == "invalid-json" || mode == "wrong-json-type" {
				_, err = f.a.feeRate(ctx, f.account.Network)
			} else {
				_, err = f.a.request(ctx, f.account.Network, "GET", "/status", nil)
			}
			if err == nil || strings.Contains(err.Error(), "private-") {
				t.Fatal("transport failure lost classification or exposed provider data", err)
			}
			if mode == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal("observation cancellation was replaced", err)
			}
			if mode == "http-rejection" {
				var rejected *chainutil.HTTPError
				if !errors.As(err, &rejected) || rejected.Status != 503 {
					t.Fatal("HTTP rejection lost typed status", err)
				}
			}
			if f.posts != 0 {
				t.Fatal("failed read submitted a transaction")
			}
		})
	}
}

type errorBitcoinBody struct{}

func (errorBitcoinBody) Read([]byte) (int, error) {
	return 0, errors.New("synthetic truncated response")
}
func (errorBitcoinBody) Close() error { return nil }

func TestBitcoinChainCheckpointAndTransactionStatusRejectContradictions(t *testing.T) {
	for _, mode := range []string{"genesis-http", "tip-http", "tip-zero", "tip-noncanonical", "head-http", "head-invalid"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				if mode == "genesis-http" && r.URL.Path == "/block-height/0" {
					return 503, "", true
				}
				if r.URL.Path == "/blocks/tip/height" {
					switch mode {
					case "tip-http":
						return 503, "", true
					case "tip-zero":
						return 200, "0", true
					case "tip-noncanonical":
						return 200, "0200", true
					}
				}
				if r.URL.Path == "/block-height/200" {
					if mode == "head-http" {
						return 503, "", true
					}
					if mode == "head-invalid" {
						return 200, "not-a-block-hash", true
					}
				}
				return 0, "", false
			})
			if _, err := f.a.Balance(context.Background(), f.account); err == nil {
				t.Fatal("unbound chain snapshot became balance evidence")
			}
		})
	}
	for _, mode := range []string{"missing-confirmed", "pending", "pending-with-block", "height-missing", "height-zero", "height-ahead", "hash-missing", "hash-invalid", "time-missing", "time-zero", "time-future", "block-http", "block-mismatch", "status-http"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			id := f.funding.TxHash().String()
			status := f.status()
			switch mode {
			case "missing-confirmed":
				delete(status, "confirmed")
			case "pending":
				status = map[string]any{"confirmed": false}
			case "pending-with-block":
				status["confirmed"] = false
			case "height-missing":
				delete(status, "block_height")
			case "height-zero":
				status["block_height"] = 0
			case "height-ahead":
				status["block_height"] = 201
			case "hash-missing":
				delete(status, "block_hash")
			case "hash-invalid":
				status["block_hash"] = "unbound"
			case "time-missing":
				delete(status, "block_time")
			case "time-zero":
				status["block_time"] = 0
			case "time-future":
				status["block_time"] = time.Now().Add(time.Hour).Unix()
			}
			raw, _ := json.Marshal(status)
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				if r.URL.Path == "/tx/"+id+"/status" {
					if mode == "status-http" {
						return 503, "", true
					}
					return 200, string(raw), true
				}
				if r.URL.Path == "/block-height/100" {
					if mode == "block-http" {
						return 503, "", true
					}
					if mode == "block-mismatch" {
						return 200, fixtureHash(99), true
					}
				}
				return 0, "", false
			})
			got, err := f.a.transactionStatus(context.Background(), f.account.Network, id, chainSnapshot{Height: 200, Hash: fixtureHash(200)})
			if mode == "pending" {
				if err != nil || got.Confirmed == nil || *got.Confirmed {
					t.Fatal("checked mempool status was not preserved", got, err)
				}
			} else if err == nil {
				t.Fatal("contradictory or unavailable confirmation became accepted status", got)
			}
			if f.posts != 0 {
				t.Fatal("status observation submitted a payment")
			}
		})
	}
	f := newEsploraFixture(t)
	if _, err := f.a.transactionStatus(context.Background(), f.account.Network, "bad-hash", chainSnapshot{Height: 200}); err == nil {
		t.Fatal("invalid transaction candidate accepted")
	}
	if _, err := f.a.chainView(context.Background(), "foreign"); err == nil {
		t.Fatal("foreign network checkpoint accepted")
	}
}

func TestBitcoinRawFundingRequiresCanonicalBytesAndRequestedHash(t *testing.T) {
	for _, mode := range []string{"http", "odd-hex", "uppercase", "oversized", "nonhex", "truncated-wire", "other-transaction"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			id := f.funding.TxHash().String()
			body := f.fundingRaw
			switch mode {
			case "odd-hex":
				body = "0"
			case "uppercase":
				body = strings.ToUpper(body)
			case "oversized":
				body = strings.Repeat("0", MaxPreviousTxBytes*2+2)
			case "nonhex":
				body = "gg"
			case "truncated-wire":
				body = "02000000"
			case "other-transaction":
				raw, _ := hex.DecodeString(body)
				raw[len(raw)-1] ^= 1
				body = hex.EncodeToString(raw)
			}
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				if r.URL.Path == "/tx/"+id+"/hex" {
					if mode == "http" {
						return 503, "", true
					}
					return 200, body, true
				}
				return 0, "", false
			})
			if tx, raw, err := f.a.rawTransaction(context.Background(), f.account.Network, id); err == nil || tx != nil || raw != "" {
				t.Fatal("unbound funding bytes became a previous output", tx, err)
			}
		})
	}
	f := newEsploraFixture(t)
	if _, _, err := f.a.rawTransaction(context.Background(), f.account.Network, strings.Repeat("g", 64)); err == nil {
		t.Fatal("nonhex transaction identity accepted")
	}
}

func TestBitcoinFeeEstimateCeilingAndPrecisionPolicy(t *testing.T) {
	for _, tc := range []struct {
		body string
		want int64
	}{{`{"6":0.01}`, 1}, {`{"6":999.001}`, 1000}, {`{"6":1000}`, 1000}, {`{}`, 0}, {`{"6":null}`, 0}, {`{"6":0}`, 0}, {`{"6":-1}`, 0}, {`{"6":1000.01}`, 0}, {`{"6":123456789012345678901234567890123}`, 0}} {
		t.Run(tc.body, func(t *testing.T) {
			f := newEsploraFixture(t)
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				if r.URL.Path == "/fee-estimates" {
					return 200, tc.body, true
				}
				return 0, "", false
			})
			rate, err := f.a.feeRate(context.Background(), f.account.Network)
			if tc.want == 0 {
				if err == nil {
					t.Fatal("unavailable/unsafe fee estimate accepted", rate)
				}
			} else if err != nil || rate != tc.want {
				t.Fatal("fractional sat/vbyte estimate was not conservatively rounded", rate, err)
			}
		})
	}
	f := newEsploraFixture(t)
	bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
		if r.URL.Path == "/fee-estimates" {
			return 503, "", true
		}
		return 0, "", false
	})
	if _, err := f.a.Prepare(context.Background(), f.account, f.transfer(strconv.FormatInt(Dust, 10))); err == nil || f.posts != 0 {
		t.Fatal("unavailable fee service prepared or submitted a payment", err)
	}
}
