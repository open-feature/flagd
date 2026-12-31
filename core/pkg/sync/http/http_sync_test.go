package http

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	stdsync "sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-feature/flagd/core/pkg/logger"
	"github.com/open-feature/flagd/core/pkg/sync"
	syncmock "github.com/open-feature/flagd/core/pkg/sync/http/mock"
	"github.com/open-feature/flagd/core/pkg/sync/syncmetrics"
	synctesting "github.com/open-feature/flagd/core/pkg/sync/testing"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	msdk "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.uber.org/mock/gomock"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"
)

func buildHeaders(m map[string][]string) http.Header {
	h := http.Header{}
	for k, v := range m {
		for _, val := range v {
			h.Add(k, val)
		}
	}
	return h
}

type readinessHTTPClient struct{}

func (readinessHTTPClient) Do(*http.Request) (*http.Response, error) {
	return &http.Response{
		Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
		Body:       io.NopCloser(strings.NewReader("{}")),
		StatusCode: http.StatusOK,
	}, nil
}

func TestSimpleSync(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPoller := synctesting.NewMockPoller()

	mockClient := syncmock.NewMockClient(ctrl)
	responseBody := "test response"
	resp := &http.Response{
		Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
		Body:       io.NopCloser(strings.NewReader(responseBody)),
		StatusCode: http.StatusOK,
	}
	mockClient.EXPECT().Do(gomock.Any()).Return(resp, nil)

	httpSync := Sync{
		uri:         "http://localhost/flags",
		client:      mockClient,
		poller:      mockPoller,
		lastBodySHA: "",
		logger:      logger.NewLogger(nil, false),
	}

	ctx := context.Background()
	dataSyncChan := make(chan sync.DataSync, 1)

	go func() {
		err := httpSync.Sync(ctx, dataSyncChan)
		if err != nil {
			log.Fatalf("Error start sync: %s", err.Error())
			return
		}
	}()

	data := <-dataSyncChan

	if data.FlagData != responseBody {
		t.Errorf("expected content: %s, but received content: %s", responseBody, data.FlagData)
	}
}

func TestIsReadyRaceFreeDuringHTTPStartup(t *testing.T) {
	const attempts = 100

	for i := 0; i < attempts; i++ {
		httpSync := Sync{
			uri:      "http://localhost/flags",
			client:   readinessHTTPClient{},
			poller:   synctesting.NewMockPoller(),
			logger:   logger.NewLogger(nil, false),
			interval: 1,
		}

		start := make(chan struct{})
		var wg stdsync.WaitGroup
		wg.Add(2)

		go func() {
			defer wg.Done()
			<-start
			if err := httpSync.Sync(context.Background(), make(chan sync.DataSync, 1)); err != nil {
				t.Errorf("sync: %v", err)
			}
		}()

		go func() {
			defer wg.Done()
			<-start
			_ = httpSync.IsReady()
		}()

		close(start)
		wg.Wait()
	}
}

func TestExtensionWithQSSync(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockPoller := synctesting.NewMockPoller()

	mockClient := syncmock.NewMockClient(ctrl)
	responseBody := "test response"
	resp := &http.Response{
		Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
		Body:       io.NopCloser(strings.NewReader(responseBody)),
		StatusCode: http.StatusOK,
	}
	mockClient.EXPECT().Do(gomock.Any()).Return(resp, nil)

	httpSync := Sync{
		uri:         "http://localhost/flags.json?env=dev",
		client:      mockClient,
		poller:      mockPoller,
		lastBodySHA: "",
		logger:      logger.NewLogger(nil, false),
	}

	ctx := context.Background()
	dataSyncChan := make(chan sync.DataSync, 1)

	go func() {
		err := httpSync.Sync(ctx, dataSyncChan)
		if err != nil {
			log.Fatalf("Error start sync: %s", err.Error())
			return
		}
	}()

	data := <-dataSyncChan

	if data.FlagData != responseBody {
		t.Errorf("expected content: %s, but received content: %s", responseBody, data.FlagData)
	}
}

func TestHTTPSync_Fetch(t *testing.T) {
	ctrl := gomock.NewController(t)

	tests := map[string]struct {
		setup          func(t *testing.T, client *syncmock.MockClient)
		uri            string
		authHeader     string
		eTagHeader     string
		lastBodySHA    string
		handleResponse func(*testing.T, *Sync, string, error)
	}{
		"success": {
			setup: func(_ *testing.T, client *syncmock.MockClient) {
				client.EXPECT().Do(gomock.Any()).Return(&http.Response{
					Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
					Body:       io.NopCloser(strings.NewReader("test response")),
					StatusCode: http.StatusOK,
				}, nil)
			},
			uri: "http://localhost",
			handleResponse: func(t *testing.T, _ *Sync, fetched string, err error) {
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}
				expected := "test response"
				if fetched != expected {
					t.Errorf("expected fetched to be: '%s', got: '%s'", expected, fetched)
				}
			},
		},
		"return an error if no uri": {
			setup: func(_ *testing.T, _ *syncmock.MockClient) {},
			handleResponse: func(t *testing.T, _ *Sync, _ string, err error) {
				if err == nil {
					t.Error("expected err, got nil")
				}
			},
		},
		"update last body sha": {
			setup: func(_ *testing.T, client *syncmock.MockClient) {
				client.EXPECT().Do(gomock.Any()).Return(&http.Response{
					Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
					Body:       io.NopCloser(strings.NewReader("test response")),
					StatusCode: http.StatusOK,
				}, nil)
			},
			uri:         "http://localhost",
			lastBodySHA: "",
			handleResponse: func(t *testing.T, httpSync *Sync, _ string, err error) {
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}

				expectedLastBodySHA := "UjeJHtCU_wb7OHK-tbPoHycw0TqlHzkWJmH4y6cqg50="
				if httpSync.lastBodySHA != expectedLastBodySHA {
					t.Errorf(
						"expected last body sha to be: '%s', got: '%s'", expectedLastBodySHA, httpSync.lastBodySHA,
					)
				}
			},
		},
		"authorization with authHeader": {
			setup: func(t *testing.T, client *syncmock.MockClient) {
				expectedHeader := "Basic dXNlcjpwYXNz"
				client.EXPECT().Do(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
					actualAuthHeader := req.Header.Get("Authorization")
					if actualAuthHeader != expectedHeader {
						t.Fatalf("expected Authorization header to be '%s', got %s", expectedHeader, actualAuthHeader)
					}
					return &http.Response{
						Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
						Body:       io.NopCloser(strings.NewReader("test response")),
						StatusCode: http.StatusOK,
					}, nil
				})
			},
			uri:         "http://localhost",
			authHeader:  "Basic dXNlcjpwYXNz",
			lastBodySHA: "",
			handleResponse: func(t *testing.T, httpSync *Sync, _ string, err error) {
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}

				expectedLastBodySHA := "UjeJHtCU_wb7OHK-tbPoHycw0TqlHzkWJmH4y6cqg50="
				if httpSync.lastBodySHA != expectedLastBodySHA {
					t.Errorf(
						"expected last body sha to be: '%s', got: '%s'", expectedLastBodySHA, httpSync.lastBodySHA,
					)
				}
			},
		},
		"unauthorized request": {
			setup: func(_ *testing.T, client *syncmock.MockClient) {
				client.EXPECT().Do(gomock.Any()).Return(&http.Response{
					Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
					Body:       io.NopCloser(strings.NewReader("test response")),
					StatusCode: http.StatusUnauthorized,
				}, nil)
			},
			uri: "http://localhost",
			handleResponse: func(t *testing.T, _ *Sync, _ string, err error) {
				if err == nil {
					t.Fatalf("expected unauthorized request to return an error")
				}
			},
		},
		"not modified response etag matched": {
			setup: func(t *testing.T, client *syncmock.MockClient) {
				expectedIfNoneMatch := `"1af17a664e3fa8e419b8ba05c2a173169df76162a5a286e0c405b460d478f7ef"`
				client.EXPECT().Do(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
					actualIfNoneMatch := req.Header.Get("If-None-Match")
					if actualIfNoneMatch != expectedIfNoneMatch {
						t.Fatalf("expected If-None-Match header to be '%s', got %s", expectedIfNoneMatch, actualIfNoneMatch)
					}
					return &http.Response{
						Header:     buildHeaders(map[string][]string{"ETag": {expectedIfNoneMatch}}),
						Body:       io.NopCloser(strings.NewReader("")),
						StatusCode: http.StatusNotModified,
					}, nil
				})
			},
			uri:        "http://localhost",
			eTagHeader: `"1af17a664e3fa8e419b8ba05c2a173169df76162a5a286e0c405b460d478f7ef"`,
			handleResponse: func(t *testing.T, httpSync *Sync, _ string, err error) {
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}

				expectedLastBodySHA := ""
				expectedETag := `"1af17a664e3fa8e419b8ba05c2a173169df76162a5a286e0c405b460d478f7ef"`
				if httpSync.lastBodySHA != expectedLastBodySHA {
					t.Errorf(
						"expected last body sha to be: '%s', got: '%s'", expectedLastBodySHA, httpSync.lastBodySHA,
					)
				}
				if httpSync.eTag != expectedETag {
					t.Errorf(
						"expected last etag to be: '%s', got: '%s'", expectedETag, httpSync.eTag,
					)
				}
			},
		},
		"modified response etag mismatched": {
			setup: func(t *testing.T, client *syncmock.MockClient) {
				expectedIfNoneMatch := `"1af17a664e3fa8e419b8ba05c2a173169df76162a5a286e0c405b460d478f7ef"`
				client.EXPECT().Do(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
					actualIfNoneMatch := req.Header.Get("If-None-Match")
					if actualIfNoneMatch != expectedIfNoneMatch {
						t.Fatalf("expected If-None-Match header to be '%s', got %s", expectedIfNoneMatch, actualIfNoneMatch)
					}

					newContent := "\"Hey there!\""
					newETag := `"c2e01ce63d90109c4c7f4f6dcea97ed1bb2b51e3647f36caf5acbe27413a24bb"`

					return &http.Response{
						Header: buildHeaders(map[string][]string{
							"Content-Type": {"application/json"},
							"ETag":         {newETag},
						}),
						Body:       io.NopCloser(strings.NewReader(newContent)),
						StatusCode: http.StatusOK,
					}, nil
				})
			},
			uri:        "http://localhost",
			eTagHeader: `"1af17a664e3fa8e419b8ba05c2a173169df76162a5a286e0c405b460d478f7ef"`,
			handleResponse: func(t *testing.T, httpSync *Sync, _ string, err error) {
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}

				expectedLastBodySHA := "wuAc5j2QEJxMf09tzql-0bsrUeNkfzbK9ay-J0E6JLs="
				expectedETag := `"c2e01ce63d90109c4c7f4f6dcea97ed1bb2b51e3647f36caf5acbe27413a24bb"`
				if httpSync.lastBodySHA != expectedLastBodySHA {
					t.Errorf(
						"expected last body sha to be: '%s', got: '%s'", expectedLastBodySHA, httpSync.lastBodySHA,
					)
				}
				if httpSync.eTag != expectedETag {
					t.Errorf(
						"expected last etag to be: '%s', got: '%s'", expectedETag, httpSync.eTag,
					)
				}
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mockClient := syncmock.NewMockClient(ctrl)

			tt.setup(t, mockClient)

			httpSync := Sync{
				uri:         tt.uri,
				client:      mockClient,
				authHeader:  tt.authHeader,
				lastBodySHA: tt.lastBodySHA,
				logger:      logger.NewLogger(nil, false),
				eTag:        tt.eTagHeader,
			}

			fetched, err := httpSync.Fetch(context.Background())
			tt.handleResponse(t, &httpSync, fetched, err)
		})
	}
}

func TestNewHTTP_PassesHeaders(t *testing.T) {
	headers := map[string]string{"x-custom": "value"}
	config := sync.SourceConfig{
		URI:      "http://localhost",
		Provider: "http",
		Headers:  headers,
	}
	httpSync := NewHTTP(config, logger.NewLogger(nil, false), nil, 5)
	require.Equal(t, map[string]string{"X-Custom": "value"}, httpSync.headers)
}

func TestHTTPSync_CustomHeaders(t *testing.T) {
	tests := map[string]struct {
		authHeader    string
		headers       map[string]string
		assertRequest func(t *testing.T, req *http.Request)
	}{
		"injects custom headers": {
			headers: map[string]string{"X-Interop-Gateway-Host": "myhost", "X-Tenant-ID": "tenant1"},
			assertRequest: func(t *testing.T, req *http.Request) {
				require.Equal(t, "myhost", req.Header.Get("X-Interop-Gateway-Host"))
				require.Equal(t, "tenant1", req.Header.Get("X-Tenant-ID"))
			},
		},
		"sets Host header via req.Host": {
			headers: map[string]string{"Host": "custom-host.example.com"},
			assertRequest: func(t *testing.T, req *http.Request) {
				require.Equal(t, "custom-host.example.com", req.Host)
				require.Empty(t, req.Header.Get("Host"))
			},
		},
		"custom headers override authHeader": {
			authHeader: "Bearer original-token",
			headers:    map[string]string{"Authorization": "Bearer custom-token", "X-Custom": "custom-value"},
			assertRequest: func(t *testing.T, req *http.Request) {
				require.Equal(t, "Bearer custom-token", req.Header.Get("Authorization"))
				require.Equal(t, "custom-value", req.Header.Get("X-Custom"))
			},
		},
		"authHeader preserved when not overridden": {
			authHeader: "Bearer token123",
			headers:    map[string]string{"X-Custom": "custom-value"},
			assertRequest: func(t *testing.T, req *http.Request) {
				require.Equal(t, "Bearer token123", req.Header.Get("Authorization"))
				require.Equal(t, "custom-value", req.Header.Get("X-Custom"))
			},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			mockClient := syncmock.NewMockClient(ctrl)

			mockClient.EXPECT().Do(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
				tt.assertRequest(t, req)
				return &http.Response{
					Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
					Body:       io.NopCloser(strings.NewReader("{}")),
					StatusCode: http.StatusOK,
				}, nil
			})

			httpSync := Sync{
				uri:        "http://localhost",
				client:     mockClient,
				authHeader: tt.authHeader,
				headers:    tt.headers,
				logger:     logger.NewLogger(nil, false),
			}

			_, err := httpSync.Fetch(context.Background())
			require.NoError(t, err)
		})
	}
}

func TestHTTPSync_AuthHeaderPath(t *testing.T) {
	headerFile := filepath.Join(t.TempDir(), "auth-header")
	require.NoError(t, os.WriteFile(headerFile, []byte("Bearer from-file\n"), 0o600))

	var gotAuth []string
	ctrl := gomock.NewController(t)
	mockClient := syncmock.NewMockClient(ctrl)
	mockClient.EXPECT().Do(gomock.Any()).DoAndReturn(func(req *http.Request) (*http.Response, error) {
		gotAuth = append(gotAuth, req.Header.Get("Authorization"))
		return &http.Response{
			Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
			Body:       io.NopCloser(strings.NewReader("{}")),
			StatusCode: http.StatusOK,
		}, nil
	}).Times(2)

	httpSync := Sync{
		uri:            "http://localhost",
		client:         mockClient,
		authHeader:     "Bearer inline",
		authHeaderPath: headerFile,
		logger:         logger.NewLogger(nil, false),
	}

	_, err := httpSync.Fetch(context.Background())
	require.NoError(t, err)

	// rotated secret is picked up on the next request
	require.NoError(t, os.WriteFile(headerFile, []byte("Bearer rotated"), 0o600))
	_, err = httpSync.Fetch(context.Background())
	require.NoError(t, err)

	require.Equal(t, []string{"Bearer from-file", "Bearer rotated"}, gotAuth)
}

func TestHTTPSync_AuthHeaderPathMissingFile(t *testing.T) {
	ctrl := gomock.NewController(t)
	mockClient := syncmock.NewMockClient(ctrl)
	mockClient.EXPECT().Do(gomock.Any()).Times(0)

	httpSync := Sync{
		uri:            "http://localhost",
		client:         mockClient,
		authHeaderPath: filepath.Join(t.TempDir(), "missing"),
		logger:         logger.NewLogger(nil, false),
	}

	_, err := httpSync.Fetch(context.Background())
	require.ErrorContains(t, err, "error reading authHeaderPath")
}

func TestNewHTTP_PassesAuthHeaderPath(t *testing.T) {
	config := sync.SourceConfig{
		URI:            "http://localhost",
		Provider:       "http",
		AuthHeaderPath: "/etc/secrets/auth-header",
	}
	httpSync := NewHTTP(config, logger.NewLogger(nil, false), nil, 5)
	require.Equal(t, "/etc/secrets/auth-header", httpSync.authHeaderPath)
}

func TestHTTPSync_Resync(t *testing.T) {
	ctrl := gomock.NewController(t)
	source := "http://localhost"
	emptyFlagData := "{}"

	tests := map[string]struct {
		setup             func(t *testing.T, client *syncmock.MockClient)
		uri               string
		lastBodySHA       string
		handleResponse    func(*testing.T, *Sync, string, error)
		wantErr           bool
		wantNotifications []sync.DataSync
	}{
		"success": {
			setup: func(_ *testing.T, client *syncmock.MockClient) {
				client.EXPECT().Do(gomock.Any()).Return(&http.Response{
					Header:     buildHeaders(map[string][]string{"Content-Type": {"application/json"}}),
					Body:       io.NopCloser(strings.NewReader(emptyFlagData)),
					StatusCode: http.StatusOK,
				}, nil)
			},
			uri: source,
			handleResponse: func(t *testing.T, _ *Sync, fetched string, err error) {
				if err != nil {
					t.Fatalf("fetch: %v", err)
				}
				expected := "test response"
				if fetched != expected {
					t.Errorf("expected fetched to be: '%s', got: '%s'", expected, fetched)
				}
			},
			wantErr: false,
			wantNotifications: []sync.DataSync{
				{
					FlagData: emptyFlagData,
					Source:   source,
				},
			},
		},
		"error response": {
			setup: func(_ *testing.T, _ *syncmock.MockClient) {},
			handleResponse: func(t *testing.T, _ *Sync, _ string, err error) {
				if err == nil {
					t.Error("expected err, got nil")
				}
			},
			wantErr:           true,
			wantNotifications: []sync.DataSync{},
		},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			mockClient := syncmock.NewMockClient(ctrl)

			d := make(chan sync.DataSync, len(tt.wantNotifications))

			tt.setup(t, mockClient)

			httpSync := Sync{
				uri:         tt.uri,
				client:      mockClient,
				lastBodySHA: tt.lastBodySHA,
				logger:      logger.NewLogger(nil, false),
			}

			err := httpSync.ReSync(context.Background(), d)
			if tt.wantErr && err == nil {
				t.Errorf("got no error for %s", name)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("got error for %s %s", name, err.Error())
			}
			for _, dataSync := range tt.wantNotifications {
				select {
				case x := <-d:
					if x.FlagData != dataSync.FlagData || x.Source != dataSync.Source {
						t.Errorf("unexpected datasync received %v vs %v", x, dataSync)
					}
				case <-time.After(2 * time.Second):
					t.Error("expected datasync not received", dataSync)
				}
			}
			select {
			case x := <-d:
				t.Error("unexpected datasync received", x)
			case <-time.After(2 * time.Second):
			}
		})
	}
}

func TestHTTPSync_getClient(t *testing.T) {
	oauth := &sync.OAuthCredentialHandler{
		ClientID:     "myClientID",
		ClientSecret: "myClientSecret",
		TokenURL:     "http://localhost",
	}
	oauthDelay := &sync.OAuthCredentialHandler{
		ClientID:     "myClientID",
		ClientSecret: "myClientSecret",
		TokenURL:     "http://localhost",
		ReloadDelayS: 10000,
	}
	client := &http.Client{
		Timeout: time.Second * 10,
	}
	oauthClientCredential := &clientcredentials.Config{
		ClientID:     oauth.ClientID,
		ClientSecret: oauth.ClientSecret,
		TokenURL:     oauth.TokenURL,
		AuthStyle:    oauth2.AuthStyleAutoDetect,
	}
	tests := map[string]struct {
		config sync.SourceConfig
		client *http.Client
	}{
		"no http client no oauth": {
			config: sync.SourceConfig{},
		},
		"no http client yes oauth": {
			config: sync.SourceConfig{
				OAuth: oauth,
			},
		},
		"no http client yes oauth reload": {
			config: sync.SourceConfig{
				OAuth: oauthDelay,
			},
		},
		"yes http client no oauth": {
			config: sync.SourceConfig{},
			client: client,
		},
		"yes http client yes oauth": {
			config: sync.SourceConfig{
				OAuth: oauth,
			},
			client: client,
		},
		"yes http client yes oauth reload": {
			config: sync.SourceConfig{
				OAuth: oauthDelay,
			},
			client: oauthClientCredential.Client(context.Background()),
		},
	}

	l := logger.NewLogger(nil, false)
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			httpSync := NewHTTP(tt.config, l, synctesting.NewMockPoller(), 5)
			if tt.client != nil {
				// we have a cached HTTP client already
				httpSync.client = tt.client
				httpClient, ok := httpSync.getClient().(*http.Client)
				require.True(t, ok, "expected http client")
				if tt.config.OAuth != nil {
					// we use oauth so client should be different
					require.IsType(t, &oauth2.Transport{}, httpClient.Transport)
				} else {
					// we don't use oauth so client should be the same
					require.Equal(t, tt.client, httpClient)
				}

			}
			require.NotNil(t, httpSync.getClient())
		})
	}
}

type oauthHttpMock struct {
	count      int
	lastParams url.Values
	lastHeader http.Header
}

func TestHTTPSync_OAuth(t *testing.T) {
	// given
	const clientID = "clientID"
	const clientSecret = "clientSecret"
	const oauthPath = "/oauth"
	const bearerToken = "mySecretBearerToken"

	tests := map[string]struct {
		oauthResponse          int
		expectedHttpCallCount  int
		expectedOauthCallCount int
		expectedBeaerToken     string
	}{
		"success": {
			oauthResponse:          http.StatusOK,
			expectedHttpCallCount:  2,
			expectedOauthCallCount: 1,
			expectedBeaerToken:     fmt.Sprintf("Bearer %s", bearerToken),
		},
		"oauth error": {
			oauthResponse:          http.StatusInternalServerError,
			expectedHttpCallCount:  0,
			expectedOauthCallCount: 2,
			expectedBeaerToken:     "",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			oauthMock := &oauthHttpMock{}
			httpMock := &oauthHttpMock{}
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, oauthPath) {
					body, _ := io.ReadAll(r.Body)
					params, _ := url.ParseQuery(string(body))
					oauthMock.lastParams = params
					oauthMock.lastHeader = r.Header
					oauthMock.count++
					w.WriteHeader(tt.oauthResponse)
					w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
					_, err := w.Write([]byte(fmt.Sprintf("access_token=%s&scope=mockscope&token_type=bearer", bearerToken)))
					if err != nil {
						t.Fatalf("cannot write response: %v", err)
					}
					return
				}
				httpMock.lastHeader = r.Header
				httpMock.count++
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer ts.Close()
			l := logger.NewLogger(nil, false)
			s := NewHTTP(sync.SourceConfig{
				URI:        ts.URL,
				AuthHeader: "Bearer it_should_be_replaced_by_oauth",
				OAuth: &sync.OAuthCredentialHandler{
					ClientID:     clientID,
					ClientSecret: clientSecret,
					TokenURL:     ts.URL + oauthPath,
					ReloadDelayS: 10000,
				},
			}, l, synctesting.NewMockPoller(), 5)
			d := make(chan sync.DataSync, 1)
			// when we call resync multiple times
			err := s.ReSync(context.Background(), d)
			err2 := s.ReSync(context.Background(), d)
			// then

			// we only get errors when fetching the HTTP data
			require.ErrorContains(t, err, "500 Internal Server Error")
			require.ErrorContains(t, err2, "500 Internal Server Error")

			// the OAuth endpoint is the right amount of times
			require.Equal(t, tt.expectedOauthCallCount, oauthMock.count)

			// the Beaerer token is replaced by the OAuth values
			require.Equal(t, tt.expectedBeaerToken, httpMock.lastHeader.Get("Authorization"))
			require.Equal(t, tt.expectedHttpCallCount, httpMock.count)
		})
	}
}

func TestHTTPSync_OAuthFolderSecrets(t *testing.T) {
	// given
	const (
		clientID               = "clientID"
		clientSecret           = "clientSecret"
		oauthPath              = "/oauth"
		bearerToken            = "mySecretBearerToken"
		folderName             = "flagd_oauth_test"
		secretClientID         = "mySecretClientID"
		secretClientSecret     = "mySecretClientSecret"
		secretClientID_new     = "newClientID"
		secretClientSecret_new = "newClientSecret"
	)
	// given an oauth server
	oauthMock := &oauthHttpMock{}
	flagsPath := "/flags.json"

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, oauthPath) {
			// mock token response
			body, _ := io.ReadAll(r.Body)
			params, _ := url.ParseQuery(string(body))
			oauthMock.lastParams = params
			oauthMock.lastHeader = r.Header
			oauthMock.count++
			w.WriteHeader(http.StatusOK)
			w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
			_, err := w.Write([]byte(fmt.Sprintf("access_token=%s&scope=mockscope&token_type=bearer", bearerToken)))
			if err != nil {
				t.Fatalf("cannot write response: %v", err)
			}
			return
		} else if strings.HasSuffix(r.URL.Path, flagsPath) {
			// mock flags response
			_, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("cannot read request: %v", err)
			}

			w.WriteHeader(http.StatusOK)
			w.Header().Set("Content-Type", "application/json")
			_, err = w.Write([]byte(fmt.Sprintf(`{"flagKey": {"default": true}}`)))
			if err != nil {
				t.Fatalf("cannot write response: %v", err)
			}
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer ts.Close()
	// given credentials stored on a folder
	dir, err := os.MkdirTemp("", folderName)
	defer func(path string) {
		e := os.RemoveAll(path)
		if e != nil {
			fmt.Printf("Cannot delete %s: %v", path, e)
		}
	}(dir)
	require.NoError(t, err)

	err = os.WriteFile(dir+"/client-id", []byte(secretClientID), 0644)
	require.NoError(t, err)
	err = os.WriteFile(dir+"/client-secret", []byte(secretClientSecret), 0644)
	require.NoError(t, err)

	l := logger.NewLogger(nil, false)
	s := NewHTTP(sync.SourceConfig{
		URI:        ts.URL + flagsPath,
		AuthHeader: "Bearer it_should_be_replaced_by_oauth",
		OAuth: &sync.OAuthCredentialHandler{
			ClientID:     clientID,
			ClientSecret: clientSecret,
			Folder:       dir,
			TokenURL:     ts.URL + oauthPath,
			ReloadDelayS: 0, // we force loading the secret at each req
		},
	}, l, synctesting.NewMockPoller(), 5)
	d := make(chan sync.DataSync, 2)
	// when we fire the HTTP call
	err = s.ReSync(context.Background(), d)
	if err != nil {
		t.Fatalf("resync failed: %v", err)
	}

	// then the right secrets are used
	require.Equal(t, secretClientID, oauthMock.lastParams.Get("client_id"))
	require.Equal(t, secretClientSecret, oauthMock.lastParams.Get("client_secret"))

	// when we change the secrets
	err = os.WriteFile(dir+"/client-id", []byte(secretClientID_new), 0644)
	require.NoError(t, err)
	err = os.WriteFile(dir+"/client-secret", []byte(secretClientSecret_new), 0644)
	require.NoError(t, err)

	// then the new HTTP call will use the new value
	err = s.ReSync(context.Background(), d)
	if err != nil {
		t.Fatalf("resync failed: %v", err)
	}
	require.Equal(t, secretClientID_new, oauthMock.lastParams.Get("client_id"))
	require.Equal(t, secretClientSecret_new, oauthMock.lastParams.Get("client_secret"))
}

func TestHTTPSync_RecordsPollResult(t *testing.T) {
	reader := msdk.NewManualReader()
	recorder := syncmetrics.NewRecorder(msdk.NewMeterProvider(msdk.WithReader(reader)))

	var fail atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"flags":{}}`))
	}))
	defer srv.Close()

	mockPoller := synctesting.NewMockPoller()
	hs := &Sync{
		uri:                 srv.URL + "/flags",
		client:              srv.Client(),
		poller:              mockPoller,
		logger:              logger.NewLogger(nil, false),
		syncMetricsRecorder: recorder,
	}
	ch := make(chan sync.DataSync, 1)
	require.NoError(t, hs.Sync(context.Background(), ch))
	<-ch

	counts := func() map[string]int64 {
		var rm metricdata.ResourceMetrics
		require.NoError(t, reader.Collect(context.Background(), &rm))
		out := map[string]int64{}
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name != "feature_flag.flagd.sync.client.poll" {
					continue
				}
				for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
					v, _ := dp.Attributes.Value(attribute.Key(syncmetrics.AttrResult))
					out[v.AsString()] = dp.Value
				}
			}
		}
		return out
	}

	require.Empty(t, counts(), "the initial fetch must not be counted")

	mockPoller.Tick() // unchanged body
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 1}, counts())

	fail.Store(true)
	mockPoller.Tick()
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 1, syncmetrics.ResultError: 1}, counts())

	fail.Store(false)
	mockPoller.Tick()
	require.Equal(t, map[string]int64{syncmetrics.ResultOK: 2, syncmetrics.ResultError: 1}, counts())
}
