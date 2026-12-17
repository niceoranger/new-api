package system_setting

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/QuantumNous/new-api/setting/config"
)

// LegalSettings holds the public legal documents and the operator identity shown
// on the about and legal pages. The default documents are templates: replace
// every placeholder before going live.
type LegalSettings struct {
	UserAgreement string `json:"user_agreement"`
	PrivacyPolicy string `json:"privacy_policy"`
	RefundPolicy  string `json:"refund_policy"`
	OperatorName  string `json:"operator_name"`
	ContactEmail  string `json:"contact_email"`
	ICPLicense    string `json:"icp_license"`
	PSBLicense    string `json:"psb_license"`
	LicenseNotice string `json:"license_notice"`
}

const defaultUserAgreement = `本协议由【运营主体】（以下简称“本站”）与您就使用本服务达成。请在使用前仔细阅读，您勾选同意或实际使用本服务，即表示您已阅读并同意本协议全部内容。

## 一、服务内容

本站提供 AI 模型 API 聚合、转发及相关管理服务。具体可用模型、价格和限额以页面展示为准。模型能力由上游服务商提供。

## 二、账户与安全

1. 您应提供真实、合法的注册信息，并妥善保管账户、密码、API Key 及二次验证凭证。
2. 账户仅限您本人使用，不得出租、出借、出售或与他人共享。
3. 因您保管不善导致的账户被盗用、额度损失，由您自行承担；发现异常应立即联系【联系邮箱】。
4. 本站不会通过任何方式索要您的密码、验证码或完整 API Key。

## 三、使用规范

1. 您不得利用本服务从事违反法律法规、侵犯他人权益、危害网络安全或规避上游服务条款的行为，不得利用本服务制作、复制、发布或传播法律、行政法规禁止的信息。
2. 您应对自己通过本服务提交的内容以及使用生成结果的行为负责。
3. 本站有权对违规账户采取限制、暂停或终止服务等措施。

## 四、充值与退款

充值、套餐与退款规则以《退款条款》及页面说明为准。未使用的余额可按《退款条款》申请退回；已消耗额度不支持退回。

## 五、服务变更与中断

本站可能因维护、上游调整、不可抗力等原因暂停或变更部分服务，并将尽合理努力提前公告。因第三方上游服务中断导致的损失，本站不承担超出未使用余额的责任。

## 六、免责声明

本服务按“现状”提供。本站不对模型的准确性、完整性或特定用途适用性作出保证。您应自行评估并承担使用 AI 输出产生的风险。

## 七、协议变更

本站可不时修订本协议，修订后的协议将在页面公布。您不同意修订内容的，可以停止使用并按《退款条款》申请退回未使用余额；继续使用即视为接受修订内容。

## 八、适用法律与争议解决

本协议的订立、效力、解释和履行适用中华人民共和国法律。因本协议产生的争议，双方应友好协商解决；协商不成的，任何一方均可向有管辖权的人民法院提起诉讼。

## 九、联系方式

运营主体：【运营主体】
联系邮箱：【联系邮箱】
ICP备案号：【ICP备案号】`

const defaultPrivacyPolicy = `本政策说明【运营主体】（以下简称“本站”）如何收集、使用、存储和保护您的个人信息。请在使用本服务前仔细阅读。

## 一、我们收集的信息

1. 账户信息：用户名、邮箱、密码（仅存储不可逆的哈希值）、二次验证状态。
2. 使用信息：API 调用记录、所调用的模型、token 用量、请求时间、IP 地址、错误日志。
3. 支付信息：订单号、支付渠道、金额与状态。本站不收集、不存储您的银行卡号、支付密码或完整支付凭证。
4. 开票信息：当您申请开具发票时，我们需要收集发票抬头、纳税人识别号、接收邮箱；申请增值税专用发票时，还需收集企业注册地址、联系电话、开户银行及银行账号，仅用于开具发票及履行财税法定义务。

## 二、信息用途

用于提供登录、计费、额度管理、开票、风控、故障排查、安全审计、履行法定义务和服务改进。未经您同意，我们不会将您的个人信息用于上述目的之外的用途。

## 三、信息共享

除以下情形外，本站不会向第三方出售或共享您的个人信息：

1. 为完成支付而向支付渠道提供必要的订单信息；
2. 为提供模型服务，将您请求中必要的内容传输给提供该模型的上游服务商；
3. 法律法规要求或有权机关依法要求。

## 四、向境外提供个人信息

本站接入的上游模型服务商中，有位于中华人民共和国境外的服务商。当您调用由境外服务商提供的模型时，您的请求内容会经由境外节点或直接传输至境外，并由该服务商按其自身的隐私政策处理。我们仅传输完成该次调用所必需的内容，请勿在请求中提交您无权提供或不愿出境的敏感个人信息。

## 五、存储与保护

1. 我们采取传输加密、访问控制、最小权限等措施保护您的个人信息。
2. 账户信息在您的账户存续期间保存，账户注销后予以删除或匿名化；交易记录、开票信息及财务审计记录按照法律法规要求的期限保存。
3. 网络日志依法留存不少于六个月。
4. 发生或者可能发生个人信息泄露、篡改、丢失的，我们将立即采取补救措施，并依法通知监管部门和您。

## 六、您的权利

1. 您可以在账户的安全设置中自行注销账户，也可以通过【联系邮箱】申请查阅、复制、更正、补充、删除您的个人信息，撤回同意，或转移您的个人信息。
2. 我们将在核实身份后十五个工作日内答复并处理。
3. 注销账户前，请先按《退款条款》处理未使用的余额及待处理的订单或开票申请。

## 七、Cookie 与本地存储

本站使用 Cookie 和浏览器本地存储维持登录状态、保存语言和主题偏好。您可以通过浏览器设置管理或清除这些数据，清除后可能需要重新登录。

## 八、未成年人

本服务不面向未满 18 周岁的未成年人。若您为未成年人，请在监护人同意和指导下使用。我们不会在知情的情况下收集不满十四周岁未成年人的个人信息。

## 九、政策更新

我们可能适时更新本政策，并在页面公布。更新涉及处理目的、处理方式或信息种类变更的，我们会依法重新征得您的同意。

## 十、联系方式

运营主体：【运营主体】
联系邮箱：【联系邮箱】
ICP备案号：【ICP备案号】`

const defaultRefundPolicy = `本条款适用于【运营主体】（以下简称“本站”）提供的充值余额与订阅套餐服务。

## 一、未使用余额

1. 您充值后未消耗的余额，可自充值成功之日起 30 日内联系【联系邮箱】申请退回。
2. 本站在核实申请后 7 个工作日内发起退款，退款按原支付渠道退回，到账时间以支付渠道为准。
3. 因渠道限制无法原路退回的，本站将与您协商其他合法方式。
4. 退款金额以实际支付金额为准，已使用的优惠、赠送额度及已开票金额将相应扣减。

## 二、已消耗额度

已用于 API 调用、订阅套餐或其他已交付服务的额度不支持退款。

## 三、订阅套餐

订阅套餐一经生效，除法律法规另有规定或本站另有说明外，不支持中途退款。因本站原因导致套餐无法继续提供的，按未使用期限比例协商退款。

## 四、停止提供服务

因本站原因导致服务无法继续提供，或本站决定停止运营的，我们将提前公告，并按未使用的余额和未到期的套餐为您办理退款。

## 五、拒付与争议

如发生支付渠道拒付、撤单或争议，本站有权暂停相关账户的额度使用，并在核实后冲减相应额度或订单。

## 六、发票

已开具发票的订单申请退款时，您应配合退回发票或提供红冲所需资料；未配合的，本站有权暂缓退款。

## 七、联系方式

运营主体：【运营主体】
联系邮箱：【联系邮箱】
ICP备案号：【ICP备案号】`

var defaultLegalSettings = LegalSettings{
	UserAgreement: defaultUserAgreement,
	PrivacyPolicy: defaultPrivacyPolicy,
	RefundPolicy:  defaultRefundPolicy,
	OperatorName:  "",
	ContactEmail:  "",
	ICPLicense:    "",
	PSBLicense:    "",
	LicenseNotice: "",
}

func init() {
	config.GlobalConfig.Register("legal", &defaultLegalSettings)
}

func GetLegalSettings() *LegalSettings {
	return &defaultLegalSettings
}

// EffectiveUserAgreement, EffectivePrivacyPolicy and EffectiveRefundPolicy
// return the document that may be published. The built-in templates contain
// operator placeholders; a document is withheld until the matching operator
// fields are filled, instead of going live with visible placeholder text.
func EffectiveUserAgreement() string {
	return resolveLegalText(defaultLegalSettings.UserAgreement)
}

func EffectivePrivacyPolicy() string {
	return resolveLegalText(defaultLegalSettings.PrivacyPolicy)
}

func EffectiveRefundPolicy() string {
	return resolveLegalText(defaultLegalSettings.RefundPolicy)
}

// HasPublishedLegalDocs reports whether all three core legal documents resolve
// to publishable text (with required placeholders replaced or customized).
func HasPublishedLegalDocs() bool {
	return EffectiveUserAgreement() != "" && EffectivePrivacyPolicy() != "" && EffectiveRefundPolicy() != ""
}

// LegalDocsVersion returns a deterministic short SHA-256 digest of the three
// currently published legal documents for consent audit logging, or "" when not
// all three documents are published.
func LegalDocsVersion() string {
	ua, pp, rp := EffectiveUserAgreement(), EffectivePrivacyPolicy(), EffectiveRefundPolicy()
	if ua == "" || pp == "" || rp == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(ua + "\x00" + pp + "\x00" + rp))
	return hex.EncodeToString(sum[:8])
}

func resolveLegalText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	required := []struct {
		placeholder string
		value       string
	}{
		{"【运营主体】", defaultLegalSettings.OperatorName},
		{"【联系邮箱】", defaultLegalSettings.ContactEmail},
	}
	for _, replacement := range required {
		if !strings.Contains(text, replacement.placeholder) {
			continue
		}
		val := strings.TrimSpace(replacement.value)
		if val == "" {
			return ""
		}
		text = strings.ReplaceAll(text, replacement.placeholder, val)
	}
	// ICP filing is China-specific; overseas deployments leave ICPLicense empty,
	// so strip lines containing the optional placeholder instead of withholding
	// the entire legal document.
	const icpPlaceholder = "【ICP备案号】"
	if strings.Contains(text, icpPlaceholder) {
		icp := strings.TrimSpace(defaultLegalSettings.ICPLicense)
		if icp != "" {
			text = strings.ReplaceAll(text, icpPlaceholder, icp)
		} else {
			lines := strings.Split(text, "\n")
			kept := make([]string, 0, len(lines))
			for _, line := range lines {
				if strings.Contains(line, icpPlaceholder) {
					continue
				}
				kept = append(kept, line)
			}
			text = strings.TrimSpace(strings.Join(kept, "\n"))
		}
	}
	return text
}
