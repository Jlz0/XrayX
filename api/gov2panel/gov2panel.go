package gov2panel

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Jlz0/XrayX/api"
	"github.com/gogf/gf/v2/encoding/gjson"
	"github.com/gogf/gf/v2/frame/g"
	"github.com/gogf/gf/v2/net/gclient"
	"github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/infra/conf"
)

// APIClient API config
type APIClient struct {
	ctx                 context.Context
	APIHost             string
	NodeID              int
	Key                 string
	NodeType            string
	EnableVless         bool
	VlessFlow           string
	Timeout             int
	SpeedLimit          float64
	DeviceLimit         int
	RuleListPath        string
	DisableCustomConfig bool

	LocalRuleList []api.DetectRule
}

// New create an api instance
func New(apiConfig *api.Config) *APIClient {

	//https://goframe.org/pages/viewpage.action?pageId=1114381

	apiClient := &APIClient{
		ctx:                 context.Background(),
		APIHost:             apiConfig.APIHost,
		NodeID:              apiConfig.NodeID,
		Key:                 apiConfig.Key,
		NodeType:            apiConfig.NodeType,
		EnableVless:         apiConfig.EnableVless,
		VlessFlow:           apiConfig.VlessFlow,
		Timeout:             apiConfig.Timeout,
		SpeedLimit:          apiConfig.SpeedLimit, // was never copied, so the global limit was ignored
		DeviceLimit:         apiConfig.DeviceLimit,
		RuleListPath:        apiConfig.RuleListPath,
		DisableCustomConfig: apiConfig.DisableCustomConfig,

		LocalRuleList: api.LoadLocalRuleList(apiConfig.RuleListPath), //加载本地路由规则
	}
	return apiClient
}

func (c *APIClient) GetNodeInfo() (nodeInfo *api.NodeInfo, err error) {

	apiPath := "/api/server/config"
	reslutJson, err := c.sendRequest(
		nil,
		"POST",
		apiPath,
		g.Map{})
	if err != nil {
		return nil, err
	}

	if reslutJson.Get("data").String() == "" {
		return nil, errors.New("gov2panel node config data is null")
	}

	if reslutJson.Get("data.port").Int() == 0 {
		return nil, errors.New("server port must > 0")
	}

	nodeInfo = new(api.NodeInfo)
	err = reslutJson.Get("data").Scan(nodeInfo)
	if err != nil {
		return nil, fmt.Errorf("parse node info failed: \nError: %v", err)
	}

	routes := make([]route, 0)
	err = reslutJson.Get("data.routes").Scan(&routes)
	if err != nil {
		return nil, fmt.Errorf("parse node routes failed: \nError: %v", err)
	}

	nodeInfo.NodeType = c.NodeType
	nodeInfo.NodeID = c.NodeID
	nodeInfo.EnableVless = c.EnableVless
	nodeInfo.VlessFlow = c.VlessFlow

	nodeInfo.AlterID = 0

	nodeInfo.NameServerConfig = parseDNSConfig(routes)

	return nodeInfo, nil

}

func parseDNSConfig(routes []route) (nameServerList []*conf.NameServerConfig) {

	nameServerList = make([]*conf.NameServerConfig, 0)
	for i := range routes {
		if routes[i].Action == "dns" {
			nameServerList = append(nameServerList, &conf.NameServerConfig{
				Address: &conf.Address{Address: net.ParseAddress(routes[i].ActionValue)},
				Domains: routes[i].Match,
			})
		}
	}

	return
}

// GetUserList will pull user form panel
func (c *APIClient) GetUserList() (UserList *[]api.UserInfo, err error) {

	apiPath := "/api/server/user"

	switch c.NodeType {
	case "V2ray", "Trojan", "Shadowsocks", "Vmess", "Vless":
		break
	default:
		return nil, fmt.Errorf("unsupported node type: %s", c.NodeType)
	}

	reslutJson, err := c.sendRequest(
		nil,
		"GET",
		apiPath,
		g.Map{})
	if err != nil {
		return nil, err
	}

	var users []*user
	if err := reslutJson.Get("data.users").Scan(&users); err != nil {
		return nil, fmt.Errorf("parse user list failed: %w", err)
	}

	userList := make([]api.UserInfo, 0, len(users))
	for i := 0; i < len(users); i++ {
		// gjson/gvar turns a `null` array element into a zero value user; such an
		// entry must not become a node user with an empty UUID.
		if users[i] == nil || users[i].Id <= 0 {
			continue
		}
		u := api.UserInfo{
			UID:  users[i].Id,
			UUID: users[i].Uuid,
		}

		// Support 1.7.1 speed limit
		u.SpeedLimit = api.EffectiveSpeedLimit(c.SpeedLimit, float64(users[i].SpeedLimit))

		u.DeviceLimit = c.DeviceLimit // todo waiting v2board send configuration
		u.Email = u.UUID + "@gov2panel.user"
		if c.NodeType == "Shadowsocks" {
			u.Passwd = u.UUID
		}
		userList = append(userList, u)
	}

	return &userList, nil
}

func (c *APIClient) ReportNodeStatus(nodeStatus *api.NodeStatus) (err error) {
	return
}

func (c *APIClient) ReportNodeOnlineUsers(onlineUser *[]api.OnlineUser) (err error) {
	return
}

// ReportUserTraffic reports the user traffic
func (c *APIClient) ReportUserTraffic(userTraffic *[]api.UserTraffic) (err error) {
	apiPath := "/api/server/push"
	// sendRequest already validates the transport, the HTTP status and the
	// panel "code" field.
	_, err = c.sendRequest(
		nil,
		"POST",
		apiPath,
		g.Map{
			"data": userTraffic,
		})
	if err != nil {
		return err
	}

	return nil
}

func (c *APIClient) Describe() api.ClientInfo {
	return api.ClientInfo{APIHost: c.APIHost, NodeID: c.NodeID, Key: c.Key, NodeType: c.NodeType}
}

// GetNodeRule implements the API interface
func (c *APIClient) GetNodeRule() (*[]api.DetectRule, error) {
	ruleList := c.LocalRuleList

	apiPath := "/api/server/config"
	reslutJson, err := c.sendRequest(
		nil,
		"POST",
		apiPath,
		g.Map{})
	if err != nil {
		return nil, err
	}

	routes := make([]route, 0)
	err = reslutJson.Get("data.routes").Scan(&routes)
	if err != nil {
		return nil, fmt.Errorf("parse node routes failed: \nError: %v", err)
	}

	for i := range routes {
		if routes[i].Action == "block" {
			for _, v := range routes[i].Match {
				ruleList = api.AppendDetectRule(ruleList, i, v)
			}

		}
	}

	return &ruleList, nil

}

func (c *APIClient) ReportIllegal(detectResultList *[]api.DetectResult) (err error) {
	return
}

func (c *APIClient) Debug() {

}

// sendRequest 统一请求接口
func (c *APIClient) sendRequest(headerM map[string]string, method string, url string, data g.Map) (*gjson.Json, error) {
	requestURL := api.AssembleURL(c.APIHost, url)

	client := gclient.New()

	if c.Timeout > 0 {
		client.SetTimeout(time.Duration(c.Timeout) * time.Second) //方法用于设置当前请求超时时间
	} else {
		client.SetTimeout(5 * time.Second)
	}
	client.Retry(3, 10*time.Second) //方法用于设置请求失败时重连次数和重连间隔。

	client.SetHeaderMap(headerM)
	client.SetHeader("Content-Type", "application/json")

	if data == nil {
		data = g.Map{}
	}
	data["token"] = c.Key
	data["node_id"] = c.NodeID

	var (
		gResponse *gclient.Response
		err       error
	)

	switch method {
	case "GET":
		gResponse, err = client.Get(c.ctx, requestURL, data)
	case "POST":
		gResponse, err = client.Post(c.ctx, requestURL, data)
	default:
		return nil, fmt.Errorf("unsupported method: %s", method)
	}

	if err != nil {
		return nil, fmt.Errorf("request %s failed: %w", requestURL, api.RedactError(err))
	}
	if gResponse == nil || gResponse.Response == nil {
		return nil, fmt.Errorf("request %s failed: empty response", requestURL)
	}
	defer gResponse.Close()

	body := gResponse.ReadAllString()
	if gResponse.StatusCode >= 400 {
		return nil, fmt.Errorf("request %s failed: http status %d, body: %s", requestURL, gResponse.StatusCode, api.SanitizeBody([]byte(body)))
	}
	// An unparsable body (HTML error page, empty answer, ...) used to be treated
	// as "code 0" and therefore as a success: traffic reports were dropped.
	if !gjson.Valid(body) {
		return nil, fmt.Errorf("request %s failed: invalid json response %q", requestURL, api.SanitizeBody([]byte(body)))
	}

	reslutJson := gjson.New(body)
	if reslutJson.Get("code").Int() != 0 {
		return nil, fmt.Errorf("request %s failed: panel code %d, message: %s", requestURL, reslutJson.Get("code").Int(), api.RedactSecrets(reslutJson.Get("message").String()))
	}

	return reslutJson, nil
}
