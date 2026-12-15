//go:build windows

package ipc

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"ferry/internal/wintrust"
	"math"
	"os"
	"path/filepath"
	"regexp"
)

var hex64Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ServiceMeta is written by the elevated installer to an admin-only directory
// and binds the FerryCore service to one user SID, binary SHA-256, and token.
type ServiceMeta struct {
	AuthorizedUserSID string `json:"authorizedUserSid"`
	GUIExePath        string `json:"guiExePath"`
	GUIExeSHA256      string `json:"guiExeSha256"`
	CoreExeSHA256     string `json:"coreExeSha256"`
	Token             string `json:"token"`
}

// ClientAuth is readable only by SYSTEM, Administrators, and the authorized GUI user.
type ClientAuth struct {
	CoreExeSHA256 string `json:"coreExeSha256"`
	Token         string `json:"token"`
	GUIExePath    string `json:"guiExePath,omitempty"`
	GUIExeSHA256  string `json:"guiExeSha256,omitempty"`
}

func GenerateServiceToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", errors.New("无法生成服务通信密钥")
	}
	return hex.EncodeToString(raw[:]), nil
}

// HashFileLocked resolves parent aliases and locks the physical directory chain
// and file. The final file component remains subject to wintrust reparse checks.
func HashFileLocked(path string) (digest, finalPath string, release func() error, err error) {
	path, err = resolveGUIImagePath(path)
	if err != nil {
		return "", "", nil, err
	}
	file, err := wintrust.Open(path)
	if err != nil {
		return "", "", nil, err
	}
	sum, _, err := file.Digest(math.MaxInt64 - 1)
	if err != nil {
		return "", "", nil, errors.Join(err, file.Close())
	}
	return sum, file.FinalPath(), file.Close, nil
}

func (m ServiceMeta) Validate() error {
	if _, err := parseUserSID(m.AuthorizedUserSID); err != nil {
		return err
	}
	if !filepath.IsAbs(m.GUIExePath) || !hex64Pattern.MatchString(m.GUIExeSHA256) || !hex64Pattern.MatchString(m.CoreExeSHA256) || !hex64Pattern.MatchString(m.Token) {
		return errors.New("服务认证元数据无效")
	}
	return nil
}

func (a ClientAuth) Validate() error {
	if !hex64Pattern.MatchString(a.CoreExeSHA256) || !hex64Pattern.MatchString(a.Token) {
		return errors.New("服务客户端认证凭据无效")
	}
	if a.GUIExePath != "" && !filepath.IsAbs(a.GUIExePath) {
		return errors.New("服务客户端认证凭据无效")
	}
	if a.GUIExeSHA256 != "" && !hex64Pattern.MatchString(a.GUIExeSHA256) {
		return errors.New("服务客户端认证凭据无效")
	}
	return nil
}

func WriteServiceAuthFiles(paths InstallPaths, meta ServiceMeta) error {
	if err := meta.Validate(); err != nil {
		return err
	}
	if err := ProtectDataDir(paths.DataDir); err != nil {
		return err
	}
	if err := ProtectDataDir(paths.ServiceDir); err != nil {
		return err
	}
	if err := ProtectClientAuthDir(paths.ClientAuthDir, meta.AuthorizedUserSID); err != nil {
		return err
	}
	if err := writeProtectedAuthFile(paths.ServiceMetaPath, meta, ""); err != nil {
		return errors.New("无法写入受保护服务元数据")
	}
	if err := writeProtectedAuthFile(paths.ClientAuthPath, clientAuthForMeta(meta), meta.AuthorizedUserSID); err != nil {
		return errors.New("无法写入受保护服务客户端凭据")
	}
	return nil
}

func writeProtectedAuthFile(path string, payload any, clientReadSID string) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return err
	}
	if clientReadSID == "" {
		return ProtectAdminFile(path)
	}
	if err := takeAdminOwnership(path); err != nil {
		return err
	}
	return ProtectClientReadFile(path, clientReadSID)
}

func clientAuthForMeta(meta ServiceMeta) ClientAuth {
	return ClientAuth{
		CoreExeSHA256: meta.CoreExeSHA256,
		Token:         meta.Token,
		GUIExePath:    meta.GUIExePath,
		GUIExeSHA256:  meta.GUIExeSHA256,
	}
}

func ReadServiceMeta(path string) (ServiceMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ServiceMeta{}, errors.New("无法读取服务认证元数据")
	}
	var meta ServiceMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return ServiceMeta{}, errors.New("服务认证元数据格式无效")
	}
	if err := meta.Validate(); err != nil {
		return ServiceMeta{}, err
	}
	return meta, nil
}

func ReadClientAuth(path string) (ClientAuth, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ClientAuth{}, errors.New("无法读取服务客户端凭据")
	}
	var auth ClientAuth
	if err := json.Unmarshal(data, &auth); err != nil {
		return ClientAuth{}, errors.New("服务客户端凭据格式无效")
	}
	if err := auth.Validate(); err != nil {
		return ClientAuth{}, err
	}
	return auth, nil
}
