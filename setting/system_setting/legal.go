package system_setting

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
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

const defaultUserAgreement = `本协议由【运营主体】（以下简称“本站”）与您就使用本服务达成。请在使用前仔细阅读。

## 一、服务内容

本站提供 AI 模型 API 聚合、转发及相关管理服务。具体可用模型、价格和限额以页面展示为准。

## 二、账户与安全

1. 您应提供真实、合法的注册信息，并妥善保管账户、密码、API Key 及二次验证凭证。
2. 因您保管不善导致的账户被盗用、额度损失，由您自行承担；发现异常应立即联系【联系邮箱】。
3. 本站不会通过任何方式索要您的密码、验证码或完整 API Key。

## 三、使用规范

您不得利用本服务从事违反法律法规、侵犯他人权益、危害网络安全或规避上游服务条款的行为。本站有权对违规账户采取限制、暂停或终止服务等措施。

## 四、充值与退款

充值、套餐与退款规则以《退款条款》及页面说明为准。未使用的余额可按《退款条款》申请退回；已消耗额度不支持退回。

## 五、服务变更与中断

本站可能因维护、上游调整、不可抗力等原因暂停或变更部分服务，并将尽合理努力提前公告。因第三方上游服务中断导致的损失，本站不承担超出未使用余额的责任。

## 六、免责声明

本服务按“现状”提供。本站不对模型的准确性、完整性或特定用途适用性作出保证。您应自行评估并承担使用 AI 输出产生的风险。

## 七、协议变更

本站可不时修订本协议，修订后的协议将在页面公布。继续使用即视为接受修订内容。

## 八、联系方式

运营主体：【运营主体】
联系邮箱：【联系邮箱】
ICP备案号：【ICP备案号】`

const defaultPrivacyPolicy = `本政策说明【运营主体】（以下简称“本站”）如何收集、使用、存储和保护您的个人信息。

## 一、我们收集的信息

1. 账户信息：用户名、邮箱、登录凭证、二次验证状态。
2. 使用信息：API 调用记录、模型、token 用量、请求时间、IP 地址、错误日志。
3. 支付信息：订单号、支付渠道、金额与状态。本站不存储您的银行卡号、支付密码或完整支付凭证。

## 二、信息用途

用于提供登录、计费、额度管理、风控、故障排查、安全审计和服务改进。

## 三、信息共享

除以下情形外，本站不会向第三方出售或共享您的个人信息：

1. 为完成支付而向支付渠道提供必要的订单信息；
2. 为提供模型服务而向上游服务商转发必要的请求内容；
3. 法律法规要求或有权机关依法要求。

## 四、存储与保护

我们采取访问控制、加密传输、最小权限等措施保护数据，并在实现处理目的所需的最短期限内保留。日志和审计记录的保留期限以系统配置为准。

## 五、您的权利

您可以通过【联系邮箱】申请查询、更正或删除您的个人信息。法律法规另有规定的除外。

## 六、Cookie 与本地存储

本站使用 Cookie 和浏览器本地存储维持登录状态、保存语言和主题偏好。您可以通过浏览器设置管理或清除这些数据。

## 七、未成年人

本服务不面向未满 18 周岁的未成年人。若您为未成年人，请在监护人同意和指导下使用。

## 八、联系方式

运营主体：【运营主体】
联系邮箱：【联系邮箱】
ICP备案号：【ICP备案号】`

const defaultRefundPolicy = `本条款适用于【运营主体】（以下简称“本站”）提供的充值余额与订阅套餐服务。

## 一、未使用余额

1. 您充值后未消耗的余额，可自充值成功之日起 30 日内联系【联系邮箱】申请退回。
2. 退款按原支付渠道退回；因渠道限制无法原路退回的，本站将与您协商其他合法方式。
3. 退款金额以实际支付金额为准，已使用的优惠、赠送额度及已开票金额将相应扣减。

## 二、已消耗额度

已用于 API 调用、订阅套餐或其他已交付服务的额度不支持退款。

## 三、订阅套餐

订阅套餐一经生效，除法律法规另有规定或本站另有说明外，不支持中途退款。因本站原因导致套餐无法继续提供的，按未使用期限比例协商退款。

## 四、拒付与争议

如发生支付渠道拒付、撤单或争议，本站有权暂停相关账户的额度使用，并在核实后冲减相应额度或订单。

## 五、开票

已开具发票的订单申请退款时，您应配合退回发票或提供红冲所需资料；未配合的，本站有权暂缓退款。

## 六、联系方式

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

func resolveLegalText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	operatorDisplay := strings.TrimSpace(defaultLegalSettings.OperatorName)
	if operatorDisplay == "" {
		operatorDisplay = strings.TrimSpace(common.SystemName)
	}
	required := []struct {
		placeholder string
		value       string
	}{
		{"【运营主体】", operatorDisplay},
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
