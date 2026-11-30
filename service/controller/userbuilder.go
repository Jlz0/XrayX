package controller

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/sagernet/sing-shadowsocks/shadowaead_2022"
	C "github.com/sagernet/sing/common"
	"github.com/xtls/xray-core/common/errors"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/infra/conf"
	"github.com/xtls/xray-core/proxy/shadowsocks"
	"github.com/xtls/xray-core/proxy/shadowsocks_2022"
	"github.com/xtls/xray-core/proxy/trojan"
	"github.com/xtls/xray-core/proxy/vless"

	"github.com/Jlz0/XrayX/api"
)

// aeadMethods lists the AEAD ciphers that support multi-user Shadowsocks.
// Shadowsocks-Plugin nodes silently drop users whose cipher is not in this set,
// so the list doubles as the validation table for that node type.
var aeadMethods = map[shadowsocks.CipherType]struct{}{
	shadowsocks.CipherType_AES_128_GCM:        {},
	shadowsocks.CipherType_AES_256_GCM:        {},
	shadowsocks.CipherType_CHACHA20_POLY1305:  {},
	shadowsocks.CipherType_XCHACHA20_POLY1305: {},
}

// addNewUser builds the protocol users for the node type and registers them on
// the node's inbound handler.
func (c *Controller) addNewUser(userInfo []api.UserInfo, nodeInfo *api.NodeInfo) error {
	if len(userInfo) == 0 {
		return nil
	}
	tag := c.tagOf()

	var users []*protocol.User
	switch nodeInfo.NodeType {
	case "V2ray", "Vmess", "Vless":
		if useVless(nodeInfo) {
			users = c.buildVlessUser(userInfo, nodeInfo, tag)
		} else {
			users = c.buildVmessUser(userInfo, tag)
		}
	case "Trojan":
		users = c.buildTrojanUser(userInfo, tag)
	case "Shadowsocks":
		users = c.buildSSUser(userInfo, nodeInfo.CypherMethod, tag)
	case "Shadowsocks-Plugin":
		users = c.buildSSPluginUser(userInfo, tag)
	default:
		return fmt.Errorf("unsupported node type: %s", nodeInfo.NodeType)
	}

	// Entries skipped while building (invalid key material) are nil; the add
	// path must not fail because of one bad user.
	compacted := make([]*protocol.User, 0, len(users))
	for _, user := range users {
		if user != nil {
			compacted = append(compacted, user)
		}
	}
	if len(compacted) < len(users) {
		c.logger.Warnf("skipped %d user(s) with unusable credentials for %s", len(users)-len(compacted), tag)
	}
	if err := c.addUsers(compacted, tag); err != nil {
		return err
	}
	c.logger.Infof("added %d user(s) to %s", len(compacted), tag)
	return nil
}

// useVless reports whether the node speaks VLESS instead of VMess.
func useVless(nodeInfo *api.NodeInfo) bool {
	if nodeInfo.EnableVless {
		return true
	}
	// The second half of the original condition was always false for a node whose
	// type is "Vmess"; keep the intent (NodeType == "Vless") but say it plainly.
	return nodeInfo.NodeType == "Vless"
}

func (c *Controller) buildVmessUser(userInfo []api.UserInfo, tag string) []*protocol.User {
	users := make([]*protocol.User, len(userInfo))
	for i, user := range userInfo {
		vmessAccount := &conf.VMessAccount{
			ID:       user.UUID,
			Security: "auto",
		}
		users[i] = &protocol.User{
			Level:   0,
			Email:   buildUserTag(tag, &user), // Email: InboundTag|email|uid
			Account: serial.ToTypedMessage(vmessAccount.Build()),
		}
	}
	return users
}

func (c *Controller) buildVlessUser(userInfo []api.UserInfo, nodeInfo *api.NodeInfo, tag string) []*protocol.User {
	users := make([]*protocol.User, len(userInfo))
	for i, user := range userInfo {
		vlessAccount := &vless.Account{
			Id:   user.UUID,
			Flow: nodeInfo.VlessFlow,
		}
		users[i] = &protocol.User{
			Level:   0,
			Email:   buildUserTag(tag, &user),
			Account: serial.ToTypedMessage(vlessAccount),
		}
	}
	return users
}

func (c *Controller) buildTrojanUser(userInfo []api.UserInfo, tag string) []*protocol.User {
	users := make([]*protocol.User, len(userInfo))
	for i, user := range userInfo {
		trojanAccount := &trojan.Account{
			Password: user.UUID,
		}
		users[i] = &protocol.User{
			Level:   0,
			Email:   buildUserTag(tag, &user),
			Account: serial.ToTypedMessage(trojanAccount),
		}
	}
	return users
}

func (c *Controller) buildSSUser(userInfo []api.UserInfo, method string, tag string) []*protocol.User {
	users := make([]*protocol.User, len(userInfo))
	for i, user := range userInfo {
		// shadowsocks2022 key = "openssl rand -base64 32"; multi-user 2022 nodes
		// carry the cipher in the node, not in the user.
		if C.Contains(shadowaead_2022.List, strings.ToLower(method)) {
			userKey, err := c.checkShadowsocksPassword(user.Passwd, method)
			if err != nil {
				errors.LogError(context.Background(), "[UID: ", user.UID, "] ", err.Error())
				continue
			}
			users[i] = &protocol.User{
				Level:   0,
				Email:   buildUserTag(tag, &user),
				Account: serial.ToTypedMessage(&shadowsocks_2022.Account{Key: userKey}),
			}
			continue
		}
		cipherType, err := cipherFromString(method)
		if err != nil {
			errors.LogError(context.Background(), "[UID: ", user.UID, "] ", err.Error())
			continue
		}
		users[i] = &protocol.User{
			Level: 0,
			Email: buildUserTag(tag, &user),
			Account: serial.ToTypedMessage(&shadowsocks.Account{
				Password:   user.Passwd,
				CipherType: cipherType,
			}),
		}
	}
	return users
}

func (c *Controller) buildSSPluginUser(userInfo []api.UserInfo, tag string) []*protocol.User {
	users := make([]*protocol.User, len(userInfo))
	for i, user := range userInfo {
		if C.Contains(shadowaead_2022.List, strings.ToLower(user.Method)) {
			userKey, err := c.checkShadowsocksPassword(user.Passwd, user.Method)
			if err != nil {
				errors.LogError(context.Background(), "[UID: ", user.UID, "] ", err.Error())
				continue
			}
			users[i] = &protocol.User{
				Level:   0,
				Email:   buildUserTag(tag, &user),
				Account: serial.ToTypedMessage(&shadowsocks_2022.Account{Key: userKey}),
			}
			continue
		}
		// Only AEAD ciphers support multiple users on one Shadowsocks-Plugin port.
		cipherMethod, err := cipherFromString(user.Method)
		if err != nil {
			errors.LogError(context.Background(), "[UID: ", user.UID, "] ", err.Error())
			continue
		}
		if _, ok := aeadMethods[cipherMethod]; !ok {
			errors.LogError(context.Background(), "[UID: ", user.UID, "] unsupported cipher method for Shadowsocks-Plugin: ", user.Method)
			continue
		}
		users[i] = &protocol.User{
			Level: 0,
			Email: buildUserTag(tag, &user),
			Account: serial.ToTypedMessage(&shadowsocks.Account{
				Password:   user.Passwd,
				CipherType: cipherMethod,
			}),
		}
	}
	return users
}

func cipherFromString(name string) (shadowsocks.CipherType, error) {
	switch strings.ToLower(name) {
	case "aes-128-gcm", "aead_aes_128_gcm":
		return shadowsocks.CipherType_AES_128_GCM, nil
	case "aes-256-gcm", "aead_aes_256_gcm":
		return shadowsocks.CipherType_AES_256_GCM, nil
	case "chacha20-poly1305", "aead_chacha20_poly1305", "chacha20-ietf-poly1305":
		return shadowsocks.CipherType_CHACHA20_POLY1305, nil
	case "xchacha20-poly1305", "xchacha20-ietf-poly1305":
		return shadowsocks.CipherType_XCHACHA20_POLY1305, nil
	case "none", "plain":
		// Xray-core v25.11+ dropped the plaintext cipher (CipherType_NONE).
		return shadowsocks.CipherType_UNKNOWN, fmt.Errorf("plaintext shadowsocks cipher %q was removed in Xray-core v25.11; use an AEAD cipher", name)
	default:
		return shadowsocks.CipherType_UNKNOWN, fmt.Errorf("unsupported shadowsocks cipher method %q", name)
	}
}

// buildUserTag renders the "inbound|email|uid" tag that Xray-core uses as the
// per-user statistics key.
func buildUserTag(tag string, user *api.UserInfo) string {
	return fmt.Sprintf("%s|%s|%d", tag, user.Email, user.UID)
}

// buildUserTagWithTag is the explicit-tag variant used by code paths that work
// with a tag other than the currently applied one (e.g. removing users of the
// previous node right after a node change).
func buildUserTagWithTag(tag string, user *api.UserInfo) string {
	return buildUserTag(tag, user)
}

// compareUserList diffs two user snapshots by full struct equality, which is how
// XrayR decides to remove and re-add a user whose credentials or limits changed.
func compareUserList(oldList, newList []api.UserInfo) (deleted, added []api.UserInfo) {
	oldSet := make(map[api.UserInfo]struct{}, len(oldList))
	for _, user := range oldList {
		oldSet[user] = struct{}{}
	}
	newSet := make(map[api.UserInfo]struct{}, len(newList))
	for _, user := range newList {
		newSet[user] = struct{}{}
	}

	for _, user := range oldList {
		if _, stillThere := newSet[user]; !stillThere {
			deleted = append(deleted, user)
		}
	}

	addedSet := make(map[api.UserInfo]struct{}, len(newList))
	for _, user := range newList {
		if _, existed := oldSet[user]; existed {
			continue
		}
		if _, seen := addedSet[user]; seen {
			continue
		}
		addedSet[user] = struct{}{}
		added = append(added, user)
	}
	return deleted, added
}

// checkShadowsocksPassword normalises the shadowsocks2022 key reported by the
// panel: v2board stores a raw key of 16/32 bytes, Xray-core expects base64.
func (c *Controller) checkShadowsocksPassword(password string, method string) (string, error) {
	if !strings.Contains(c.panelType, "V2board") {
		return password, nil
	}
	if len(password) < 16 {
		return "", newError("shadowsocks2022 key's length must be greater than 16")
	}
	if method == "2022-blake3-aes-128-gcm" {
		return base64.StdEncoding.EncodeToString([]byte(password[:16])), nil
	}
	if len(password) < 32 {
		return "", newError("shadowsocks2022 key's length must be greater than 32")
	}
	return base64.StdEncoding.EncodeToString([]byte(password[:32])), nil
}
