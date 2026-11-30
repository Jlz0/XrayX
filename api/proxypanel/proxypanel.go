package proxypanel

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"

	"github.com/Jlz0/XrayX/api"
)

// APIClient create a api client to the panel.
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
	// deviceLimitMu guards DeviceLimit: it is filled from the node payload on
	// the first sync and read by the user list conversion, which the controller
	// may run from another goroutine.
	deviceLimitMu sync.Mutex
}

// New creat a api instance
func New(apiConfig *api.Config) *APIClient {
	client := api.NewHTTPClient(apiConfig, api.WithBaseURL(apiConfig.APIHost))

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
	}
	return apiClient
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

// apiPath builds the panel endpoint for the configured node type. The same
// three way switch used to be repeated in every single method.
func (c *APIClient) apiPath(action string) (string, error) {
	var kind string
	switch c.NodeType {
	case "V2ray", "Vmess", "Vless":
		kind = "v2ray"
	case "Trojan":
		kind = "trojan"
	case "Shadowsocks":
		kind = "ss"
	default:
		return "", fmt.Errorf("unsupported Node type: %s", c.NodeType)
	}
	return fmt.Sprintf("/api/%s/v1/%s/%d", kind, action, c.NodeID), nil
}

func (c *APIClient) createCommonRequest() *resty.Request {
	request := c.client.R().EnableTrace()
	request.SetHeader("key", c.Key)
	request.SetHeader("timestamp", strconv.FormatInt(time.Now().Unix(), 10))
	return request
}

// deviceLimit returns the device limit derived from the node payload.
func (c *APIClient) deviceLimit() int {
	c.deviceLimitMu.Lock()
	defer c.deviceLimitMu.Unlock()
	return c.DeviceLimit
}

// setDeviceLimitFromNode keeps the historical behaviour (the node payload only
// fills the limit while no limit is configured) without racing.
func (c *APIClient) setDeviceLimitFromNode(clientLimit int) {
	c.deviceLimitMu.Lock()
	defer c.deviceLimitMu.Unlock()
	if c.DeviceLimit == 0 && clientLimit > 0 {
		c.DeviceLimit = clientLimit
	}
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

	if response.Status != "success" {
		return nil, fmt.Errorf("request %s failed: status %q invalid, message: %s", url, response.Status, api.RedactSecrets(response.Message))
	}
	return response, nil
}

// GetNodeInfo will pull NodeInfo Config from proxypanel
func (c *APIClient) GetNodeInfo() (nodeInfo *api.NodeInfo, err error) {
	path, err := c.apiPath("node")
	if err != nil {
		return nil, err
	}

	res, err := c.createCommonRequest().
		SetResult(&Response{}).
		ForceContentType("application/json").
		Get(path)

	response, err := c.parseResponse(res, path, err)
	if err != nil {
		return nil, err
	}

	switch c.NodeType {
	case "V2ray", "Vmess", "Vless":
		nodeInfo, err = c.ParseV2rayNodeResponse(&response.Data)
	case "Trojan":
		nodeInfo, err = c.ParseTrojanNodeResponse(&response.Data)
	case "Shadowsocks":
		nodeInfo, err = c.ParseSSNodeResponse(&response.Data)
	default:
		return nil, fmt.Errorf("unsupported Node type: %s", c.NodeType)
	}

	if err != nil {
		res, _ := json.Marshal(response.Data)
		return nil, fmt.Errorf("parse node info failed: %s, \nError: %w", api.SanitizeBody(res), err)
	}

	return nodeInfo, nil
}

// GetUserList will pull user form proxypanel
func (c *APIClient) GetUserList() (UserList *[]api.UserInfo, err error) {
	path, err := c.apiPath("userList")
	if err != nil {
		return nil, err
	}

	res, err := c.createCommonRequest().
		SetResult(&Response{}).
		ForceContentType("application/json").
		Get(path)

	response, err := c.parseResponse(res, path, err)
	if err != nil {
		return nil, err
	}
	userList := new([]api.UserInfo)
	switch c.NodeType {
	case "V2ray", "Vmess", "Vless":
		userList, err = c.ParseV2rayUserListResponse(&response.Data)
	case "Trojan":
		userList, err = c.ParseTrojanUserListResponse(&response.Data)
	case "Shadowsocks":
		userList, err = c.ParseSSUserListResponse(&response.Data)
	default:
		return nil, fmt.Errorf("unsupported Node type: %s", c.NodeType)
	}
	if err != nil {
		res, _ := json.Marshal(response.Data)
		return nil, fmt.Errorf("parse user list failed: %s: %w", api.SanitizeBody(res), err)
	}
	return userList, nil
}

// ReportNodeStatus reports the node status to the proxypanel
func (c *APIClient) ReportNodeStatus(nodeStatus *api.NodeStatus) (err error) {
	path, err := c.apiPath("nodeStatus")
	if err != nil {
		return err
	}

	systemload := NodeStatus{
		Uptime: int(nodeStatus.Uptime),
		CPU:    fmt.Sprintf("%d%%", int(nodeStatus.CPU)),
		Mem:    fmt.Sprintf("%d%%", int(nodeStatus.Mem)),
		Disk:   fmt.Sprintf("%d%%", int(nodeStatus.Disk)),
	}

	res, err := c.createCommonRequest().
		SetBody(systemload).
		SetResult(&Response{}).
		ForceContentType("application/json").
		Post(path)

	if _, err = c.parseResponse(res, path, err); err != nil {
		return err
	}

	return nil
}

// ReportNodeOnlineUsers reports online user ip
func (c *APIClient) ReportNodeOnlineUsers(onlineUserList *[]api.OnlineUser) error {
	path, err := c.apiPath("nodeOnline")
	if err != nil {
		return err
	}

	data := make([]NodeOnline, len(*onlineUserList))
	for i, user := range *onlineUserList {
		data[i] = NodeOnline{UID: user.UID, IP: user.IP}
	}

	res, err := c.createCommonRequest().
		SetBody(data).
		SetResult(&Response{}).
		ForceContentType("application/json").
		Post(path)

	if _, err = c.parseResponse(res, path, err); err != nil {
		return err
	}

	return nil
}

// ReportUserTraffic reports the user traffic
func (c *APIClient) ReportUserTraffic(userTraffic *[]api.UserTraffic) error {
	path, err := c.apiPath("userTraffic")
	if err != nil {
		return err
	}

	data := make([]UserTraffic, len(*userTraffic))
	for i, traffic := range *userTraffic {
		data[i] = UserTraffic{
			UID:      traffic.UID,
			Upload:   traffic.Upload,
			Download: traffic.Download}
	}
	res, err := c.createCommonRequest().
		SetBody(data).
		SetResult(&Response{}).
		ForceContentType("application/json").
		Post(path)

	if _, err = c.parseResponse(res, path, err); err != nil {
		return err
	}

	return nil
}

// GetNodeRule will pull the audit rule form proxypanel
func (c *APIClient) GetNodeRule() (*[]api.DetectRule, error) {
	path, err := c.apiPath("nodeRule")
	if err != nil {
		return nil, err
	}

	res, err := c.createCommonRequest().
		SetResult(&Response{}).
		ForceContentType("application/json").
		Get(path)

	response, err := c.parseResponse(res, path, err)
	if err != nil {
		return nil, err
	}

	ruleListResponse := new(NodeRule)

	if err := json.Unmarshal(response.Data, ruleListResponse); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(ruleListResponse), err)
	}
	ruleList := c.LocalRuleList
	// Only support reject rule type
	if ruleListResponse.Mode != "reject" {
		return &ruleList, nil
	}
	for _, r := range ruleListResponse.Rules {
		if r.Type == "reg" {
			ruleList = api.AppendDetectRule(ruleList, r.ID, r.Pattern)
		}
	}

	return &ruleList, nil
}

// ReportIllegal reports the user illegal behaviors
func (c *APIClient) ReportIllegal(detectResultList *[]api.DetectResult) error {
	path, err := c.apiPath("trigger")
	if err != nil {
		return err
	}

	for _, r := range *detectResultList {
		res, err := c.createCommonRequest().
			SetBody(IllegalReport{
				RuleID: r.RuleID,
				UID:    r.UID,
				Reason: "XrayX cannot save reason",
			}).
			SetResult(&Response{}).
			ForceContentType("application/json").
			Post(path)

		if _, err = c.parseResponse(res, path, err); err != nil {
			return err
		}
	}

	return nil
}

// parseV2rayNodeInfo decodes the node payload of the v2ray family endpoints.
func parseV2rayNodeInfo(rawMessage *json.RawMessage) (*V2rayNodeInfo, error) {
	nodeInfo := new(V2rayNodeInfo)
	if err := json.Unmarshal(*rawMessage, nodeInfo); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(*rawMessage), err)
	}
	return nodeInfo, nil
}

// ParseV2rayNodeResponse parse the response for the given nodeinfor format
func (c *APIClient) ParseV2rayNodeResponse(nodeInfoResponse *json.RawMessage) (*api.NodeInfo, error) {
	v2rayNodeInfo, err := parseV2rayNodeInfo(nodeInfoResponse)
	if err != nil {
		return nil, err
	}

	speedLimit := api.EffectiveSpeedLimitUint(c.SpeedLimit, v2rayNodeInfo.SpeedLimit)
	c.setDeviceLimitFromNode(v2rayNodeInfo.ClientLimit)

	// Create GeneralNodeInfo
	nodeInfo := &api.NodeInfo{
		NodeType:          c.NodeType,
		NodeID:            c.NodeID,
		Port:              v2rayNodeInfo.V2Port,
		SpeedLimit:        speedLimit,
		AlterID:           v2rayNodeInfo.V2AlterID,
		TransportProtocol: v2rayNodeInfo.V2Net,
		FakeType:          v2rayNodeInfo.V2Type,
		EnableTLS:         v2rayNodeInfo.V2TLS,
		Path:              v2rayNodeInfo.V2Path,
		Host:              v2rayNodeInfo.V2Host,
		EnableVless:       c.EnableVless,
		VlessFlow:         c.VlessFlow,
	}

	return nodeInfo, nil
}

// ParseSSNodeResponse parse the response for the given nodeinfor format
func (c *APIClient) ParseSSNodeResponse(nodeInfoResponse *json.RawMessage) (*api.NodeInfo, error) {
	shadowsocksNodeInfo := new(ShadowsocksNodeInfo)
	if err := json.Unmarshal(*nodeInfoResponse, shadowsocksNodeInfo); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(*nodeInfoResponse), err)
	}

	speedLimit := api.EffectiveSpeedLimitUint(c.SpeedLimit, shadowsocksNodeInfo.SpeedLimit)
	c.setDeviceLimitFromNode(shadowsocksNodeInfo.ClientLimit)

	// Create GeneralNodeInfo
	nodeInfo := &api.NodeInfo{
		NodeType:          c.NodeType,
		NodeID:            c.NodeID,
		Port:              shadowsocksNodeInfo.Port,
		SpeedLimit:        speedLimit,
		TransportProtocol: "tcp",
		CypherMethod:      shadowsocksNodeInfo.Method,
	}

	return nodeInfo, nil
}

// ParseTrojanNodeResponse parse the response for the given nodeinfor format
func (c *APIClient) ParseTrojanNodeResponse(nodeInfoResponse *json.RawMessage) (*api.NodeInfo, error) {
	trojanNodeInfo := new(TrojanNodeInfo)
	if err := json.Unmarshal(*nodeInfoResponse, trojanNodeInfo); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(*nodeInfoResponse), err)
	}

	speedLimit := api.EffectiveSpeedLimitUint(c.SpeedLimit, trojanNodeInfo.SpeedLimit)
	c.setDeviceLimitFromNode(trojanNodeInfo.ClientLimit)

	// Create GeneralNodeInfo
	nodeInfo := &api.NodeInfo{
		NodeType:          c.NodeType,
		NodeID:            c.NodeID,
		Port:              trojanNodeInfo.TrojanPort,
		SpeedLimit:        speedLimit,
		TransportProtocol: "tcp",
		EnableTLS:         true,
	}

	return nodeInfo, nil
}

// ParseV2rayUserListResponse parse the response for the given userinfo format
func (c *APIClient) ParseV2rayUserListResponse(userInfoResponse *json.RawMessage) (*[]api.UserInfo, error) {
	vmessUserList := new([]*VMessUser)
	if err := json.Unmarshal(*userInfoResponse, vmessUserList); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(*userInfoResponse), err)
	}

	deviceLimit := c.deviceLimit()
	userList := make([]api.UserInfo, 0, len(*vmessUserList))
	for _, user := range *vmessUserList {
		if user == nil {
			continue
		}
		userList = append(userList, api.UserInfo{
			UID:         user.UID,
			Email:       "",
			UUID:        user.VmessUID,
			DeviceLimit: deviceLimit,
			SpeedLimit:  api.EffectiveSpeedLimitUint(c.SpeedLimit, user.SpeedLimit),
		})
	}

	return &userList, nil
}

// ParseTrojanUserListResponse parse the response for the given userinfo format
func (c *APIClient) ParseTrojanUserListResponse(userInfoResponse *json.RawMessage) (*[]api.UserInfo, error) {
	trojanUserList := new([]*TrojanUser)
	if err := json.Unmarshal(*userInfoResponse, trojanUserList); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(*userInfoResponse), err)
	}

	deviceLimit := c.deviceLimit()
	userList := make([]api.UserInfo, 0, len(*trojanUserList))
	for _, user := range *trojanUserList {
		if user == nil {
			continue
		}
		userList = append(userList, api.UserInfo{
			UID:         user.UID,
			Email:       "",
			UUID:        user.Password,
			DeviceLimit: deviceLimit,
			SpeedLimit:  api.EffectiveSpeedLimitUint(c.SpeedLimit, user.SpeedLimit),
		})
	}

	return &userList, nil
}

// ParseSSUserListResponse parse the response for the given userinfo format
func (c *APIClient) ParseSSUserListResponse(userInfoResponse *json.RawMessage) (*[]api.UserInfo, error) {
	ssUserList := new([]*SSUser)
	if err := json.Unmarshal(*userInfoResponse, ssUserList); err != nil {
		return nil, fmt.Errorf("unmarshal %s failed: %w", reflect.TypeOf(*userInfoResponse), err)
	}

	deviceLimit := c.deviceLimit()
	userList := make([]api.UserInfo, 0, len(*ssUserList))
	for _, user := range *ssUserList {
		if user == nil {
			continue
		}
		userList = append(userList, api.UserInfo{
			UID:         user.UID,
			Email:       "",
			Passwd:      user.Password,
			DeviceLimit: deviceLimit,
			SpeedLimit:  api.EffectiveSpeedLimitUint(c.SpeedLimit, user.SpeedLimit),
		})
	}

	return &userList, nil
}
