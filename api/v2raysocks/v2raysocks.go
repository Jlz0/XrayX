package v2raysocks

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/bitly/go-simplejson"
	"github.com/go-resty/resty/v2"
	"github.com/sagernet/sing-shadowsocks/shadowaead_2022"
	C "github.com/sagernet/sing/common"

	"github.com/Jlz0/XrayX/api"
)

// APIClient create an api client to the panel.
type APIClient struct {
	client        *resty.Client
	APIHost       string
	NodeID        int
	Key           string
	NodeType      string
	EnableVless   bool
	VlessFlow     string
	SpeedLimit    float64
	DeviceLimit   int
	LocalRuleList []api.DetectRule
	ConfigResp    *simplejson.Json
	access        sync.Mutex
	// stateMu guards eTags, which the node monitor and the user monitor
	// goroutine of the controller may both touch.
	stateMu sync.RWMutex
	eTags   map[string]string
}

// New create an api instance
func New(apiConfig *api.Config) *APIClient {
	client := api.NewHTTPClient(apiConfig,
		api.WithUserAgent("XrayX/0.9.6"),
		// Create Key for each requests
		api.WithQueryParams(map[string]string{
			"node_id": strconv.Itoa(apiConfig.NodeID),
			"token":   apiConfig.Key,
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
	etag := response.Header().Get("Etag")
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

func (c *APIClient) parseResponse(res *resty.Response, path string, err error) (*simplejson.Json, error) {
	url := c.assembleURL(path)
	if err := api.CheckHTTPResponse(res, url, err); err != nil {
		return nil, err
	}

	rtn, parseErr := simplejson.NewJson(res.Body())
	if parseErr != nil {
		return nil, fmt.Errorf("request %s failed: invalid json response %q: %w", url, api.SanitizeBody(res.Body()), parseErr)
	}
	return rtn, nil
}

// GetNodeInfo will pull NodeInfo Config from panel
func (c *APIClient) GetNodeInfo() (nodeInfo *api.NodeInfo, err error) {
	var nodeType string
	switch strings.ToLower(c.NodeType) {
	case "v2ray", "vmess", "vless":
		nodeType = "v2ray"
	case "trojan", "shadowsocks":
		nodeType = strings.ToLower(c.NodeType)
	default:
		return nil, fmt.Errorf("unsupported Node type: %s", c.NodeType)
	}
	res, err := c.client.R().
		SetHeader("If-None-Match", c.getETag("config")).
		SetQueryParams(map[string]string{
			"act":       "config",
			"node_type": nodeType,
		}).
		ForceContentType("application/json").
		Get(c.APIHost)

	// Etag identifier for a specific version of a resource. StatusCode = 304 means no changed
	if res != nil && res.StatusCode() == 304 {
		return nil, errors.New(api.NodeNotModified)
	}
	// update etag
	c.updateETag("config", res)

	response, err := c.parseResponse(res, "", err)
	if err != nil {
		return nil, err
	}

	// Only a successful config response may replace the cached one: storing the
	// nil result of a failed request used to nil out ConfigResp and made the
	// next GetNodeRule panic.
	c.access.Lock()
	c.ConfigResp = response
	c.access.Unlock()

	switch c.NodeType {
	case "V2ray", "Vmess", "Vless":
		nodeInfo, err = c.ParseV2rayNodeResponse(response)
	case "Trojan":
		nodeInfo, err = c.ParseTrojanNodeResponse(response)
	case "Shadowsocks":
		nodeInfo, err = c.ParseSSNodeResponse(response)
	default:
		return nil, fmt.Errorf("unsupported Node type: %s", c.NodeType)
	}

	if err != nil {
		res, _ := response.MarshalJSON()
		return nil, fmt.Errorf("parse node info failed: %s, \nError: %w", api.SanitizeBody(res), err)
	}

	return nodeInfo, nil
}

// GetUserList will pull user form panel
func (c *APIClient) GetUserList() (UserList *[]api.UserInfo, err error) {
	var nodeType string
	switch c.NodeType {
	case "V2ray", "Vmess", "Vless", "Trojan", "Shadowsocks":
		nodeType = strings.ToLower(c.NodeType)
	default:
		return nil, fmt.Errorf("unsupported Node type: %s", c.NodeType)
	}
	res, err := c.client.R().
		SetHeader("If-None-Match", c.getETag("user")).
		SetQueryParams(map[string]string{
			"act":       "user",
			"node_type": nodeType,
		}).
		ForceContentType("application/json").
		Get(c.APIHost)

	// Etag identifier for a specific version of a resource. StatusCode = 304 means no changed
	if res != nil && res.StatusCode() == 304 {
		return nil, errors.New(api.UserNotModified)
	}
	// update etag
	c.updateETag("user", res)

	response, err := c.parseResponse(res, "", err)
	if err != nil {
		return nil, err
	}
	numOfUsers := len(response.Get("data").MustArray())
	userList := make([]api.UserInfo, numOfUsers)
	for i := 0; i < numOfUsers; i++ {
		user := api.UserInfo{}
		user.UID = response.Get("data").GetIndex(i).Get("id").MustInt()
		switch c.NodeType {
		case "Shadowsocks":
			user.Email = response.Get("data").GetIndex(i).Get("secret").MustString()
			user.Passwd = response.Get("data").GetIndex(i).Get("secret").MustString()
			user.Method = response.Get("data").GetIndex(i).Get("cipher").MustString()
			user.SpeedLimit = response.Get("data").GetIndex(i).Get("st").MustUint64() * 1000000 / 8
			user.DeviceLimit = response.Get("data").GetIndex(i).Get("dt").MustInt()
		case "Trojan":
			user.UUID = response.Get("data").GetIndex(i).Get("password").MustString()
			user.Email = response.Get("data").GetIndex(i).Get("password").MustString()
			user.SpeedLimit = response.Get("data").GetIndex(i).Get("st").MustUint64() * 1000000 / 8
			user.DeviceLimit = response.Get("data").GetIndex(i).Get("dt").MustInt()
		case "V2ray", "Vmess", "Vless":
			user.UUID = response.Get("data").GetIndex(i).Get("uuid").MustString()
			user.Email = user.UUID + "@x.com"
			user.SpeedLimit = response.Get("data").GetIndex(i).Get("st").MustUint64() * 1000000 / 8
			user.DeviceLimit = response.Get("data").GetIndex(i).Get("dt").MustInt()
		}
		// the configured global limit wins, otherwise the panel value is kept
		user.SpeedLimit = api.EffectiveSpeedLimitUint(c.SpeedLimit, user.SpeedLimit)
		if c.DeviceLimit > 0 {
			user.DeviceLimit = c.DeviceLimit
		}

		userList[i] = user
	}
	return &userList, nil
}

// ReportUserTraffic reports the user traffic
func (c *APIClient) ReportUserTraffic(userTraffic *[]api.UserTraffic) error {

	data := make([]UserTraffic, len(*userTraffic))
	for i, traffic := range *userTraffic {
		data[i] = UserTraffic{
			UID:      traffic.UID,
			Upload:   traffic.Upload,
			Download: traffic.Download}
	}

	res, err := c.client.R().
		SetQueryParam("node_id", strconv.Itoa(c.NodeID)).
		SetQueryParams(map[string]string{
			"act":       "submit",
			"node_type": strings.ToLower(c.NodeType),
		}).
		SetBody(data).
		ForceContentType("application/json").
		Post(c.APIHost)
	_, err = c.parseResponse(res, "", err)
	if err != nil {
		return err
	}
	return nil
}

// GetNodeRule implements the API interface
func (c *APIClient) GetNodeRule() (*[]api.DetectRule, error) {
	ruleList := c.LocalRuleList

	// fix: reuse config response
	c.access.Lock()
	configResp := c.ConfigResp
	c.access.Unlock()

	// The config response is only available after a successful GetNodeInfo; it
	// is nil before the first sync and must not be dereferenced.
	if configResp == nil {
		return &ruleList, nil
	}

	ruleListResponse := configResp.Get("routing").Get("rules").GetIndex(1).Get("domain").MustStringArray()
	for i, rule := range ruleListResponse {
		ruleList = api.AppendDetectRule(ruleList, i, strings.TrimPrefix(rule, "regexp:"))
	}
	return &ruleList, nil
}

// ReportNodeStatus implements the API interface
func (c *APIClient) ReportNodeStatus(nodeStatus *api.NodeStatus) (err error) {
	systemload := NodeStatus{
		Uptime: int(nodeStatus.Uptime),
		CPU:    fmt.Sprintf("%d%%", int(nodeStatus.CPU)),
		Mem:    fmt.Sprintf("%d%%", int(nodeStatus.Mem)),
		Disk:   fmt.Sprintf("%d%%", int(nodeStatus.Disk)),
	}

	res, err := c.client.R().
		SetQueryParam("node_id", strconv.Itoa(c.NodeID)).
		SetQueryParams(map[string]string{
			"act":       "nodestatus",
			"node_type": strings.ToLower(c.NodeType),
		}).
		SetBody(systemload).
		ForceContentType("application/json").
		Post(c.APIHost)
	_, err = c.parseResponse(res, "", err)
	if err != nil {
		return err
	}
	return nil
}

// ReportNodeOnlineUsers implements the API interface
func (c *APIClient) ReportNodeOnlineUsers(onlineUserList *[]api.OnlineUser) error {
	data := make([]NodeOnline, len(*onlineUserList))
	for i, user := range *onlineUserList {
		data[i] = NodeOnline{UID: user.UID, IP: user.IP}
	}

	res, err := c.client.R().
		SetQueryParam("node_id", strconv.Itoa(c.NodeID)).
		SetQueryParams(map[string]string{
			"act":       "onlineusers",
			"node_type": strings.ToLower(c.NodeType),
		}).
		SetBody(data).
		ForceContentType("application/json").
		Post(c.APIHost)
	_, err = c.parseResponse(res, "", err)
	if err != nil {
		return err
	}
	return nil
}

// ReportIllegal implements the API interface
func (c *APIClient) ReportIllegal(detectResultList *[]api.DetectResult) error {
	data := make([]IllegalItem, len(*detectResultList))
	for i, r := range *detectResultList {
		data[i] = IllegalItem{
			UID: r.UID,
		}
	}

	res, err := c.client.R().
		SetQueryParam("node_id", strconv.Itoa(c.NodeID)).
		SetQueryParams(map[string]string{
			"act":       "illegal",
			"node_type": strings.ToLower(c.NodeType),
		}).
		SetBody(data).
		ForceContentType("application/json").
		Post(c.APIHost)
	_, err = c.parseResponse(res, "", err)
	if err != nil {
		return err
	}
	return nil
}

// firstInbound returns the first inbound of a panel config response.
//
// The old code did `tmpInboundInfo[0].(map[string]interface{})` on the raw
// decoded array, so a config without inbounds (or with a non object element)
// crashed the node with an index out of range or an unchecked type assertion.
func firstInbound(nodeInfoResponse *simplejson.Json) (*simplejson.Json, error) {
	if nodeInfoResponse == nil {
		return nil, fmt.Errorf("empty config response")
	}
	inbounds := nodeInfoResponse.Get("inbounds").MustArray()
	if len(inbounds) == 0 {
		return nil, fmt.Errorf("no inbound found in the panel config")
	}
	inbound, ok := inbounds[0].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected inbound payload type %T", inbounds[0])
	}
	marshalByte, err := json.Marshal(inbound)
	if err != nil {
		return nil, fmt.Errorf("encode inbound config failed: %w", err)
	}
	inboundInfo, err := simplejson.NewJson(marshalByte)
	if err != nil {
		return nil, fmt.Errorf("decode inbound config failed: %w", err)
	}
	return inboundInfo, nil
}

// ParseTrojanNodeResponse parse the response for the given nodeInfo format
func (c *APIClient) ParseTrojanNodeResponse(nodeInfoResponse *simplejson.Json) (*api.NodeInfo, error) {
	inboundInfo, err := firstInbound(nodeInfoResponse)
	if err != nil {
		return nil, err
	}

	port := uint32(inboundInfo.Get("port").MustUint64())
	host := inboundInfo.Get("streamSettings").Get("tlsSettings").Get("serverName").MustString()

	// Create GeneralNodeInfo
	nodeInfo := &api.NodeInfo{
		NodeType:          c.NodeType,
		NodeID:            c.NodeID,
		Port:              port,
		TransportProtocol: "tcp",
		EnableTLS:         true,
		Host:              host,
	}
	return nodeInfo, nil
}

// ParseSSNodeResponse parse the response for the given nodeInfo format
func (c *APIClient) ParseSSNodeResponse(nodeInfoResponse *simplejson.Json) (*api.NodeInfo, error) {
	var serverPsk string
	inboundInfo, err := firstInbound(nodeInfoResponse)
	if err != nil {
		return nil, err
	}

	port := uint32(inboundInfo.Get("port").MustUint64())
	method := inboundInfo.Get("settings").Get("method").MustString()
	// Shadowsocks 2022
	if C.Contains(shadowaead_2022.List, method) {
		serverPsk = inboundInfo.Get("settings").Get("password").MustString()
	}

	// Create GeneralNodeInfo
	nodeInfo := &api.NodeInfo{
		NodeType:          c.NodeType,
		NodeID:            c.NodeID,
		Port:              port,
		TransportProtocol: "tcp",
		CypherMethod:      method,
		ServerKey:         serverPsk,
	}

	return nodeInfo, nil
}

// ParseV2rayNodeResponse parse the response for the given nodeInfo format
func (c *APIClient) ParseV2rayNodeResponse(nodeInfoResponse *simplejson.Json) (*api.NodeInfo, error) {
	var path, host, serviceName string
	var header json.RawMessage
	var enableTLS bool
	var enableVless bool
	var enableReality bool
	var vlessFlow string

	inboundInfo, err := firstInbound(nodeInfoResponse)
	if err != nil {
		return nil, err
	}

	port := uint32(inboundInfo.Get("port").MustUint64())
	transportProtocol := inboundInfo.Get("streamSettings").Get("network").MustString()

	switch transportProtocol {
	case "ws":
		path = inboundInfo.Get("streamSettings").Get("wsSettings").Get("path").MustString()
		host = inboundInfo.Get("streamSettings").Get("wsSettings").Get("headers").Get("Host").MustString()
	case "httpupgrade":
		host = inboundInfo.Get("streamSettings").Get("httpupgradeSettings").Get("Host").MustString()
		path = inboundInfo.Get("streamSettings").Get("httpupgradeSettings").Get("path").MustString()
	case "splithttp":
		host = inboundInfo.Get("streamSettings").Get("splithttpSettings").Get("Host").MustString()
		path = inboundInfo.Get("streamSettings").Get("splithttpSettings").Get("path").MustString()
	case "grpc":
		if data, ok := inboundInfo.Get("streamSettings").Get("grpcSettings").CheckGet("serviceName"); ok {
			serviceName = data.MustString()
		}
	case "tcp":
		if data, ok := inboundInfo.Get("streamSettings").Get("tcpSettings").CheckGet("header"); ok {
			if httpHeader, err := data.MarshalJSON(); err != nil {
				return nil, err
			} else {
				header = httpHeader
			}
		}
	}

	enableTLS = inboundInfo.Get("streamSettings").Get("security").MustString() == "tls"
	enableVless = inboundInfo.Get("protocol").MustString() == "vless"
	enableReality = inboundInfo.Get("streamSettings").Get("security").MustString() == "reality"

	realityConfig := new(api.REALITYConfig)
	if enableVless {
		// parse reality config
		realityConfig = &api.REALITYConfig{
			Dest:             inboundInfo.Get("streamSettings").Get("realitySettings").Get("dest").MustString(),
			ProxyProtocolVer: inboundInfo.Get("streamSettings").Get("realitySettings").Get("xver").MustUint64(),
			ServerNames:      inboundInfo.Get("streamSettings").Get("realitySettings").Get("serverNames").MustStringArray(),
			PrivateKey:       inboundInfo.Get("streamSettings").Get("realitySettings").Get("privateKey").MustString(),
			MinClientVer:     inboundInfo.Get("streamSettings").Get("realitySettings").Get("minClientVer").MustString(),
			MaxClientVer:     inboundInfo.Get("streamSettings").Get("realitySettings").Get("maxClientVer").MustString(),
			MaxTimeDiff:      inboundInfo.Get("streamSettings").Get("realitySettings").Get("maxTimeDiff").MustUint64(),
			ShortIds:         inboundInfo.Get("streamSettings").Get("realitySettings").Get("shortIds").MustStringArray(),
		}
	}

	// XTLS only supports TLS and REALITY directly for now
	if (transportProtocol == "grpc" || transportProtocol == "h2") && enableReality {
		vlessFlow = ""
	} else if transportProtocol == "tcp" && enableReality {
		vlessFlow = "xtls-rprx-vision"
	} else {
		vlessFlow = c.VlessFlow
	}

	// Create GeneralNodeInfo
	// AlterID will be updated after next sync
	nodeInfo := &api.NodeInfo{
		NodeType:          c.NodeType,
		NodeID:            c.NodeID,
		Port:              port,
		AlterID:           0,
		TransportProtocol: transportProtocol,
		EnableTLS:         enableTLS,
		Path:              path,
		Host:              host,
		EnableVless:       enableVless,
		VlessFlow:         vlessFlow,
		ServiceName:       serviceName,
		Header:            header,
		EnableREALITY:     enableReality,
		REALITYConfig:     realityConfig,
	}
	return nodeInfo, nil
}
