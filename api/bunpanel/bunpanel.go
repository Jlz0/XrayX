package bunpanel

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/go-resty/resty/v2"

	"github.com/Jlz0/XrayX/api"
)

type APIClient struct {
	client           *resty.Client
	APIHost          string
	NodeID           int
	Key              string
	NodeType         string
	EnableVless      bool
	VlessFlow        string
	SpeedLimit       float64
	DeviceLimit      int
	LocalRuleList    []api.DetectRule
	LastReportOnline map[int]int
	access           sync.Mutex
	// stateMu guards eTags, shared by the node monitor and the user monitor
	// goroutine of the controller.
	stateMu sync.RWMutex
	eTags   map[string]string
}

// ReportIllegal implements api.API.
func (*APIClient) ReportIllegal(detectResultList *[]api.DetectResult) (err error) {
	return nil
}

// ReportNodeStatus implements api.API.
func (*APIClient) ReportNodeStatus(nodeStatus *api.NodeStatus) (err error) {
	return nil
}

// GetNodeRule implements api.API.
func (c *APIClient) GetNodeRule() (*[]api.DetectRule, error) {
	ruleList := c.LocalRuleList
	return &ruleList, nil
}

func New(apiConfig *api.Config) *APIClient {
	client := api.NewHTTPClient(apiConfig,
		api.WithBaseURL(apiConfig.APIHost),
		// Create Key for each requests
		api.WithQueryParams(map[string]string{
			"serverId": strconv.Itoa(apiConfig.NodeID),
			"nodeType": strings.ToLower(apiConfig.NodeType),
			"token":    apiConfig.Key,
		}),
	)

	apiClient := &APIClient{
		client:        client,
		NodeID:        apiConfig.NodeID,
		Key:           apiConfig.Key,
		APIHost:       apiConfig.APIHost,
		NodeType:      apiConfig.NodeType,
		EnableVless:   apiConfig.EnableVless,
		VlessFlow:     apiConfig.VlessFlow,
		SpeedLimit:    apiConfig.SpeedLimit,
		DeviceLimit:   apiConfig.DeviceLimit,
		LocalRuleList: api.LoadLocalRuleList(apiConfig.RuleListPath),
		eTags:         make(map[string]string),
	}
	return apiClient
}

// getETag returns the cached ETag of a resource.
func (c *APIClient) getETag(resource string) string {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.eTags[resource]
}

// updateETag stores the ETag of a resource when the panel sent a new one.
func (c *APIClient) updateETag(resource string, response *resty.Response) {
	if response == nil {
		return
	}
	etag := response.Header().Get("ETag")
	if etag == "" {
		return
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if etag != c.eTags[resource] {
		c.eTags[resource] = etag
	}
}

// Describe return a description of the client
func (c *APIClient) Describe() api.ClientInfo {
	return api.ClientInfo{APIHost: c.APIHost, NodeID: c.NodeID, Key: c.Key, NodeType: c.NodeType}
}

// Debug set the client debug for client
func (c *APIClient) Debug() {
	c.client.SetDebug(true)
}

func (c *APIClient) assembleURL(path string) string {
	return api.AssembleURL(c.APIHost, path)
}

func (c *APIClient) parseResponse(res *resty.Response, path string, err error) (*Response, error) {
	url := c.assembleURL(path)
	if err := api.CheckHTTPResponse(res, url, err); err != nil {
		return nil, err
	}

	response, ok := res.Result().(*Response)
	if !ok || response == nil {
		return nil, fmt.Errorf("request %s failed: unexpected response payload", url)
	}

	if response.StatusCode != 200 {
		return nil, fmt.Errorf("request %s failed: statusCode %d invalid, data: %s", url, response.StatusCode, api.SanitizeJSON(response.Datas))
	}
	return response, nil
}

func (c *APIClient) GetNodeInfo() (nodeInfo *api.NodeInfo, err error) {
	path := fmt.Sprintf("/v2/server/%d/get", c.NodeID)
	res, err := c.client.R().
		SetResult(&Response{}).
		SetHeader("If-None-Match", c.getETag("node")).
		ForceContentType("application/json").
		Get(path)
	// Etag identifier for a specific version of a resource. StatusCode = 304 means no changed
	if res != nil && res.StatusCode() == 304 {
		return nil, errors.New(api.NodeNotModified)
	}
	c.updateETag("node", res)

	response, err := c.parseResponse(res, path, err)
	if err != nil {
		return nil, err
	}

	nodeInfoResponse := new(Server)

	if err := json.Unmarshal(response.Datas, nodeInfoResponse); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(nodeInfoResponse), err)
	}

	nodeInfo, err = c.ParseNodeInfo(nodeInfoResponse)
	if err != nil {
		res, _ := json.Marshal(nodeInfoResponse)
		return nil, fmt.Errorf("parse node info failed: %s, \nError: %w, \nPlease check the doc of custom_config for help: https://github.com/Jlz0/XrayX/blob/main/docs/PANELS.md", api.SanitizeBody(res), err)
	}

	return nodeInfo, nil
}

func (c *APIClient) GetUserList() (UserList *[]api.UserInfo, err error) {
	path := "/v2/user/get"
	res, err := c.client.R().
		SetQueryParam("serverId", strconv.Itoa(c.NodeID)).
		SetHeader("If-None-Match", c.getETag("users")).
		SetResult(&Response{}).
		ForceContentType("application/json").
		Get(path)
	// Etag identifier for a specific version of a resource. StatusCode = 304 means no changed
	if res != nil && res.StatusCode() == 304 {
		return nil, errors.New(api.UserNotModified)
	}
	c.updateETag("users", res)

	response, err := c.parseResponse(res, path, err)
	if err != nil {
		return nil, err
	}

	userListResponse := new([]User)

	if err := json.Unmarshal(response.Datas, userListResponse); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(userListResponse), err)
	}
	userList, err := c.ParseUserListResponse(userListResponse)
	if err != nil {
		res, _ := json.Marshal(userListResponse)
		return nil, fmt.Errorf("parse user list failed: %s: %w", api.SanitizeBody(res), err)
	}
	return userList, nil
}

func (c *APIClient) ReportNodeOnlineUsers(onlineUserList *[]api.OnlineUser) error {
	c.access.Lock()
	defer c.access.Unlock()

	reportOnline := make(map[int]int)
	data := make([]OnlineUser, len(*onlineUserList))
	for i, user := range *onlineUserList {
		data[i] = OnlineUser{UID: user.UID, IP: user.IP}
		reportOnline[user.UID]++
	}
	c.LastReportOnline = reportOnline // Update LastReportOnline

	postData := &PostData{Data: data}
	path := "/v2/user/online/create"
	res, err := c.client.R().
		SetQueryParam("serverId", strconv.Itoa(c.NodeID)).
		SetBody(postData).
		SetResult(&Response{}).
		ForceContentType("application/json").
		Post(path)

	_, err = c.parseResponse(res, path, err)
	if err != nil {
		return err
	}

	return nil
}

func (c *APIClient) ReportUserTraffic(userTraffic *[]api.UserTraffic) error {

	data := make([]UserTraffic, len(*userTraffic))
	for i, traffic := range *userTraffic {
		data[i] = UserTraffic{
			UID:      traffic.UID,
			Upload:   traffic.Upload,
			Download: traffic.Download}
	}
	postData := &PostData{Data: data}
	path := "/v2/user/data-usage/create"
	res, err := c.client.R().
		SetQueryParam("serverId", strconv.Itoa(c.NodeID)).
		SetBody(postData).
		SetResult(&Response{}).
		ForceContentType("application/json").
		Post(path)
	_, err = c.parseResponse(res, path, err)
	if err != nil {
		return err
	}

	return nil
}

func (c *APIClient) ParseUserListResponse(userInfoResponse *[]User) (*[]api.UserInfo, error) {
	if userInfoResponse == nil {
		return nil, fmt.Errorf("parse user list failed: empty user list response")
	}

	c.access.Lock()
	// Clear Last report log
	defer func() {
		c.LastReportOnline = make(map[int]int)
		c.access.Unlock()
	}()

	var deviceLimit, localDeviceLimit = 0, 0
	var userList []api.UserInfo
	for _, user := range *userInfoResponse {
		if c.DeviceLimit > 0 {
			deviceLimit = c.DeviceLimit
		} else {
			deviceLimit = user.DeviceLimit
		}

		// If there is still device available, add the user
		if deviceLimit > 0 && user.AliveIP > 0 {
			lastOnline := 0
			if v, ok := c.LastReportOnline[user.ID]; ok {
				lastOnline = v
			}
			// If there are any available device.
			if localDeviceLimit = deviceLimit - user.AliveIP + lastOnline; localDeviceLimit > 0 {
				deviceLimit = localDeviceLimit
				// If this backend server has reported any user in the last reporting period.
			} else if lastOnline > 0 {
				deviceLimit = lastOnline
				// Remove this user.
			} else {
				continue
			}
		}

		userList = append(userList, api.UserInfo{
			UID:         user.ID,
			UUID:        user.UUID,
			SpeedLimit:  api.EffectiveSpeedLimit(c.SpeedLimit, user.SpeedLimit),
			DeviceLimit: deviceLimit,
			Passwd:      user.UUID,
			Email:       user.UUID + "@bunpanel.user",
		})
	}

	return &userList, nil
}

func (c *APIClient) ParseNodeInfo(nodeInfoResponse *Server) (*api.NodeInfo, error) {
	var (
		enableTLS, enableVless, enableREALITY bool
		alterID                               uint16 = 0
		tlsType, transportProtocol            string
	)

	if nodeInfoResponse == nil {
		return nil, fmt.Errorf("parse node info failed: empty node config")
	}

	nodeConfig := nodeInfoResponse
	port := uint32(nodeConfig.Port)

	switch c.NodeType {
	case "Shadowsocks":
		transportProtocol = "tcp"
	case "V2ray":
		transportProtocol = nodeConfig.Network
		tlsType = nodeConfig.Security

		if tlsType == "tls" || tlsType == "xtls" {
			enableTLS = true
		}
		if tlsType == "reality" {
			enableREALITY = true
			enableVless = true
		}
	case "Trojan":
		enableTLS = true
		tlsType = "tls"
		transportProtocol = "tcp"
	}

	// The node speed limit was never computed here, so the configured
	// SpeedLimit was silently ignored for bunpanel nodes.
	speedLimit := api.EffectiveSpeedLimit(c.SpeedLimit, 0)

	// parse reality config
	realityConfig := new(api.REALITYConfig)
	if nodeConfig.RealitySettings != nil {
		r := new(RealitySettings)
		if err := json.Unmarshal(nodeConfig.RealitySettings, r); err != nil {
			return nil, fmt.Errorf("unmarshal reality settings failed: %w", err)
		}
		realityConfig = &api.REALITYConfig{
			Dest:             r.Dest,
			ProxyProtocolVer: r.ProxyProtocolVer,
			ServerNames:      r.ServerNames,
			PrivateKey:       r.PrivateKey,
			MinClientVer:     r.MinClientVer,
			MaxClientVer:     r.MaxClientVer,
			MaxTimeDiff:      r.MaxTimeDiff,
			ShortIds:         r.ShortIds,
		}
	}
	wsConfig := new(WsSettings)
	if nodeConfig.WsSettings != nil {
		if err := json.Unmarshal(nodeConfig.WsSettings, wsConfig); err != nil {
			return nil, fmt.Errorf("unmarshal ws settings failed: %w", err)
		}
	}

	grpcConfig := new(GrpcSettigns)
	if nodeConfig.GrpcSettings != nil {
		if err := json.Unmarshal(nodeConfig.GrpcSettings, grpcConfig); err != nil {
			return nil, fmt.Errorf("unmarshal grpc settings failed: %w", err)
		}
	}

	tcpConfig := new(TcpSettings)
	if nodeConfig.TcpSettings != nil {
		if err := json.Unmarshal(nodeConfig.TcpSettings, tcpConfig); err != nil {
			return nil, fmt.Errorf("unmarshal tcp settings failed: %w", err)
		}
	}

	// Create GeneralNodeInfo
	nodeInfo := &api.NodeInfo{
		NodeType:          c.NodeType,
		NodeID:            c.NodeID,
		Port:              port,
		SpeedLimit:        speedLimit,
		AlterID:           alterID,
		TransportProtocol: transportProtocol,
		Host:              wsConfig.Headers.Host,
		Path:              wsConfig.Path,
		EnableTLS:         enableTLS,
		EnableVless:       enableVless,
		VlessFlow:         nodeConfig.Flow,
		CypherMethod:      nodeConfig.Method,
		ServiceName:       grpcConfig.ServiceName,
		Header:            tcpConfig.Header,
		EnableREALITY:     enableREALITY,
		REALITYConfig:     realityConfig,
	}

	return nodeInfo, nil
}
