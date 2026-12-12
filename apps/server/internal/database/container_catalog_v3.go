package database

import (
	"errors"
	"fmt"

	"gorm.io/gorm"
	"lure.local/server/internal/challengeruntime"
	"lure.local/server/internal/deploymentplan"
	"lure.local/server/internal/flags"
	"lure.local/server/internal/model"
)

type containerCatalogChallenge struct {
	code, title, description, category, difficulty string
	template, image, status                        string
	scenario                                       challengeruntime.Scenario
	solution                                       string
	attachment                                     catalogAttachment
}

type catalogAttachment struct {
	fileName, contentType, storagePath, sha256, flag string
	sizeBytes                                        int64
}

// CatalogAttachmentManifest is the immutable object-store contract for a
// built-in downloadable challenge. Release tooling uses it to ensure the
// bytes being uploaded match the metadata that the API will enforce.
type CatalogAttachmentManifest struct {
	StoragePath string
	SizeBytes   int64
	SHA256      string
}

// BuiltinCatalogAttachmentManifest returns every downloadable built-in asset.
// Keep this derived from containerCatalogV3 so release tooling and database
// seeding cannot drift into separate sources of truth.
func BuiltinCatalogAttachmentManifest() []CatalogAttachmentManifest {
	items := containerCatalogV3()
	attachments := make([]CatalogAttachmentManifest, 0, len(items))
	for _, item := range items {
		if !item.attachment.configured() {
			continue
		}
		attachments = append(attachments, CatalogAttachmentManifest{
			StoragePath: item.attachment.storagePath,
			SizeBytes:   item.attachment.sizeBytes,
			SHA256:      item.attachment.sha256,
		})
	}
	return attachments
}

func (attachment catalogAttachment) configured() bool {
	return attachment.fileName != "" && attachment.storagePath != "" && attachment.sizeBytes > 0 && len(attachment.sha256) == 64 && flags.ValidFormat(attachment.flag)
}

func installContainerCatalogV3(db *gorm.DB) error {
	if err := db.AutoMigrate(&model.Challenge{}, &model.ChallengeRevision{}, &model.ChallengeRuntimeAsset{}, &model.ChallengeAttachment{}, &model.ChallengeTeachingGuide{}); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		owner, err := containerCatalogOwner(tx)
		if err != nil {
			return err
		}
		for _, item := range containerCatalogV3() {
			if err := upsertContainerCatalogChallenge(tx, owner, item); err != nil {
				return fmt.Errorf("install container challenge %s: %w", item.code, err)
			}
		}
		return nil
	})
}

func containerCatalogOwner(tx *gorm.DB) (model.User, error) {
	var owner model.User
	err := tx.Where("role = ? AND disabled = ?", model.RoleTeacher, false).Order("created_at ASC").First(&owner).Error
	if err == nil {
		return owner, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.User{}, err
	}
	err = tx.Where("username = ?", "system_catalog").First(&owner).Error
	if err == nil {
		return owner, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return model.User{}, err
	}
	owner = model.User{Username: "system_catalog", Email: "system_catalog@lure.local", PasswordHash: "system-owned", Role: model.RoleTeacher, Disabled: true}
	return owner, tx.Create(&owner).Error
}

func upsertContainerCatalogChallenge(tx *gorm.DB, owner model.User, item containerCatalogChallenge) error {
	var challenge model.Challenge
	err := tx.Where("code = ? AND system_owned = ?", item.code, true).First(&challenge).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		challenge = model.Challenge{Code: item.code, OwnerID: owner.ID, SystemOwned: true, Visibility: model.ChallengeVisibilityPublic}
		if err := tx.Create(&challenge).Error; err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	revision, err := writableCatalogRevision(tx, challenge)
	if err != nil {
		return err
	}
	plan := deploymentplan.Normalize(deploymentplan.Suggestion{Difficulty: item.difficulty, AccessMode: deploymentplan.AccessPrivate, RuntimeTemplate: item.template})
	if err := tx.Model(&revision).Updates(map[string]any{
		"title": item.title, "description": item.description, "category": item.category,
		"difficulty": item.difficulty, "type": model.ChallengeTypeDynamicContainer, "status": item.status,
		"image": item.image, "image_digest": "", "runtime_template": item.template, "expose_port": 8080,
		"cpu_deci_cores": plan.CPUDeciCores, "memory_mb": plan.MemoryMB, "storage_mb": 32,
		"network_mode": deploymentplan.AccessPrivate, "access_url": "", "flag_hash": "",
	}).Error; err != nil {
		return err
	}
	if err := tx.Where("revision_id = ?", revision.ID).Delete(&model.ChallengeFlag{}).Error; err != nil {
		return err
	}
	if item.attachment.configured() {
		flag := model.ChallengeFlag{RevisionID: revision.ID, Code: "flag", Name: "最终 Flag", Description: "附件中的固定 Flag", AnswerHash: flags.Hash(item.attachment.flag), Position: 1, Final: true}
		if err := tx.Create(&flag).Error; err != nil {
			return err
		}
	}
	if item.template == deploymentplan.RuntimeBasicWeb {
		raw, err := scenarioJSON(item.scenario)
		if err != nil {
			return err
		}
		var asset model.ChallengeRuntimeAsset
		err = tx.Where("revision_id = ?", revision.ID).First(&asset).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			asset = model.ChallengeRuntimeAsset{RevisionID: revision.ID}
			if err := tx.Create(&asset).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := tx.Model(&asset).Updates(map[string]any{"file_name": challengeruntime.FileName, "content": raw, "access_mode": deploymentplan.AccessPrivate}).Error; err != nil {
			return err
		}
	} else if err := tx.Where("revision_id = ?", revision.ID).Delete(&model.ChallengeRuntimeAsset{}).Error; err != nil {
		return err
	}
	if item.attachment.configured() {
		attachment := model.ChallengeAttachment{RevisionID: revision.ID}
		err := tx.Where("revision_id = ?", revision.ID).First(&attachment).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(&attachment).Error; err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
		if err := tx.Model(&attachment).Updates(map[string]any{
			"file_name": item.attachment.fileName, "content_type": item.attachment.contentType,
			"size_bytes": item.attachment.sizeBytes, "sha256": item.attachment.sha256,
			"verification_hash": "", "storage_path": item.attachment.storagePath,
		}).Error; err != nil {
			return err
		}
	} else if err := tx.Where("revision_id = ?", revision.ID).Delete(&model.ChallengeAttachment{}).Error; err != nil {
		return err
	}

	var guide model.ChallengeTeachingGuide
	err = tx.Where("revision_id = ?", revision.ID).First(&guide).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		guide = model.ChallengeTeachingGuide{RevisionID: revision.ID}
		if err := tx.Create(&guide).Error; err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	learningObjectives := "通过可复现的现象完成一项基础安全分析。"
	keyObservations := "先记录正常结果，再比较一次有依据的变化。"
	alternativeSolutions := "可使用浏览器开发者工具或本地静态分析工具交叉验证。"
	if item.difficulty == "hard" {
		learningObjectives = "分析多步数据依赖，利用中间证据验证推理并恢复唯一完成信息。"
		keyObservations = "先核对附件协议，再确认数据关联、处理顺序与中间摘要或状态。"
		alternativeSolutions = "可用手工推导与本地脚本交叉核对；以原始校验器、重新加密结果或摘要验证恢复内容。"
	}
	if err := tx.Model(&guide).Updates(map[string]any{
		"principles":            "只在个人临时容器和题目给出的范围内验证。",
		"learning_objectives":   learningObjectives,
		"environment":           "平台按学生创建短时私有容器；容器禁止出站访问。",
		"key_observations":      keyObservations,
		"recommended_solution":  item.solution,
		"alternative_solutions": alternativeSolutions,
		"common_pitfalls":       "不要扫描题目范围外的地址，也不要把普通线索当作最终 Flag。",
		"hint_strategy":         "只提示下一项可验证动作，不直接给出参数或答案。",
		"guidance_steps":        item.solution,
		"reference_solution":    item.solution,
	}).Error; err != nil {
		return err
	}
	if err := tx.Model(&challenge).Updates(map[string]any{"owner_id": owner.ID, "system_owned": true, "visibility": model.ChallengeVisibilityPublic, "current_revision_id": revision.ID}).Error; err != nil {
		return err
	}
	return nil
}

// writableCatalogRevision only updates an unreferenced draft/current revision.
// Once a revision has been used by a training, an arena instance or an AI
// deployment receipt, it is an immutable snapshot and catalog upgrades create
// a new version instead.
func writableCatalogRevision(tx *gorm.DB, challenge model.Challenge) (model.ChallengeRevision, error) {
	if challenge.CurrentRevisionID != nil {
		var current model.ChallengeRevision
		if err := tx.First(&current, "id = ?", *challenge.CurrentRevisionID).Error; err != nil {
			return model.ChallengeRevision{}, err
		}
		referenced, err := catalogRevisionReferenced(tx, current.ID)
		if err != nil {
			return model.ChallengeRevision{}, err
		}
		if !referenced {
			return current, nil
		}
	}

	var maxVersion int
	if err := tx.Model(&model.ChallengeRevision{}).
		Where("challenge_id = ?", challenge.ID).
		Select("COALESCE(MAX(version), 0)").Scan(&maxVersion).Error; err != nil {
		return model.ChallengeRevision{}, err
	}
	revision := model.ChallengeRevision{ChallengeID: challenge.ID, Version: maxVersion + 1}
	return revision, tx.Create(&revision).Error
}

func catalogRevisionReferenced(tx *gorm.DB, revisionID string) (bool, error) {
	checks := []struct {
		model any
		query string
	}{
		{model: &model.TrainingChallenge{}, query: "challenge_revision_id = ?"},
		{model: &model.ArenaInstance{}, query: "challenge_revision_id = ?"},
		{model: &model.AIQuestionDraft{}, query: "published_revision_id = ?"},
	}
	for _, check := range checks {
		var count int64
		if err := tx.Model(check.model).Where(check.query, revisionID).Limit(1).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return true, nil
		}
	}
	return false, nil
}

func scenarioJSON(scenario challengeruntime.Scenario) (string, error) {
	scenario.SchemaVersion = challengeruntime.SchemaVersion
	raw := fmt.Sprintf(`{"schemaVersion":%q,"template":%q,"title":%q,"background":%q,"task":%q,"hint":%q,"visibleLabel":%q,"hiddenLabel":%q}`,
		scenario.SchemaVersion, scenario.Template, scenario.Title, scenario.Background, scenario.Task, scenario.Hint, scenario.VisibleLabel, scenario.HiddenLabel)
	normalized, _, err := challengeruntime.Normalize(raw)
	return normalized, err
}

func webChallenge(code, title, description, difficulty, template, background, task, hint, visible, hidden, solution string) containerCatalogChallenge {
	return containerCatalogChallenge{
		code: code, title: title, description: description, category: "web", difficulty: difficulty,
		template: deploymentplan.RuntimeBasicWeb, image: "python:3.13-slim", status: model.RevisionPublished, solution: solution,
		scenario: challengeruntime.Scenario{Template: template, Title: title, Background: background, Task: task, Hint: hint, VisibleLabel: visible, HiddenLabel: hidden},
	}
}

func attachmentChallenge(code, title, description, category, difficulty, fileName, contentType, storagePath string, sizeBytes int64, sha256, flag, solution string) containerCatalogChallenge {
	return containerCatalogChallenge{code: code, title: title, description: description, category: category, difficulty: difficulty,
		template: deploymentplan.RuntimeFileDownload, image: "python:3.13-slim", status: model.RevisionPublished, solution: solution,
		attachment: catalogAttachment{fileName: fileName, contentType: contentType, storagePath: storagePath, sizeBytes: sizeBytes, sha256: sha256, flag: flag}}
}

func containerCatalogV3() []containerCatalogChallenge {
	return []containerCatalogChallenge{
		webChallenge("001", "遮罩之下", "审阅记录中的一项内容无法正常查看，需要判断它是否仍然存在。", "easy", challengeruntime.TemplateOverlayBypass, "这是一个用于审阅内部记录的模拟页面。请判断记录内容是否完整可见。", "恢复应当显示的备注内容，并提交完成码。", "先比较记录内容与页面呈现结果是否一致。", "公开摘要", "内部审阅记录", "知识点：前端展示控制不等于内容保护。\n方案点拨：区分页面结构中的内容与负责展示的样式，观察二者是否独立。\n工具建议：浏览器开发者工具（Elements/检查器）。"),
		attachmentChallenge("002", "折页电报（简单测试用）", "从被拆分的电报片段中还原原始内容。", "crypto", "easy", "telegram.txt", "text/plain; charset=utf-8", "catalog/v1/002/telegram.txt", 140, "eebd6b2fc99312927d35c48bcb099d12fdfcd13dbb1b0f62a435a2c27d66495a", "flag{catalog-v2-002-folded-telegram}", "知识点：结构化文本复原与密码学解码不同。\n方案点拨：先识别片段之间的顺序关系，再检查拼接后的文本格式是否完整。\n工具建议：文本编辑器或命令行文本处理工具。"),
		attachmentChallenge("005", "日志中的编号", "从访问日志中找出与导出操作对应的有效记录，并还原其中的完成信息。", "forensics", "easy", "access.log", "text/plain; charset=utf-8", "catalog/v1/005/access.log", 318, "a53f5c8ded34471170e9192b918b9054ad3ed1db2d4acaff26c231c214e83799", "flag{catalog-v2-005-log-filter}", "知识点：日志字段过滤与编码识别。\n方案点拨：先建立筛选条件，再从目标记录判断字段含义，最后依据字符特征选择还原方式。\n工具建议：文本编辑器、grep/Select-String、编码解码工具。"),
		attachmentChallenge("006", "小程序检查", "观察教学样本中的可读内容，找到与题目相关的线索并还原完成信息。", "reverse", "easy", "checker.exe", "application/vnd.microsoft.portable-executable", "catalog/v1/006/checker.exe", 1582080, "d15df6a2c6d7c30e9ee3ce513dcadb51ec77664ea7cab8cff2fb4cfe31a16330", "flag{catalog-v2-006-binary-strings}", "知识点：逆向入门中的静态分析与字符串定位。\n方案点拨：不执行样本，先识别可打印字符串和相邻线索，再判断是否存在可逆文本表示。\n工具建议：strings、十六进制查看器、离线解码工具。"),
		attachmentChallenge("007", "文件身份", "判断 report.jpg 的真实文件类型，并从文件中找到可验证的完成信息。", "forensics", "easy", "report.jpg", "image/jpeg", "catalog/v1/007/report.jpg", 141, "0aac964640aa4ea919d327aa1fcd5c39926a18ae9dcc903f1a6ba2de05be20a5", "flag{catalog-v2-007-file-header}", "知识点：文件头识别与元数据取证。\n方案点拨：先用文件签名确认实际格式，再查看该格式允许的文本元数据，最后依据编码特征判断是否需要还原。\n工具建议：file、十六进制查看器、exiftool、strings。"),
		webChallenge("008", "搜索结果", "验证隔离资料搜索中的访问边界。", "medium", challengeruntime.TemplateSQLInjection, "这是一个按标题搜索资料的模拟页面，结果中包含不同可见范围的记录。", "验证搜索输入是否会影响返回结果，并找到不应公开的记录。", "先用正常标题建立结果基线，再观察特殊输入带来的变化。", "公开记录", "内部记录", "知识点：SQL 查询的输入边界与访问控制。\n方案点拨：先比较正常输入和特殊字符的响应差异，再围绕查询结构验证边界是否可控；记录现象，不直接依赖猜测。\n工具建议：浏览器开发者工具、HTTP 调试工具、SQL 语法参考。"),
		webChallenge("009", "账号边界", "在隔离资料服务中验证访问边界是否正确。", "medium", challengeruntime.TemplateIDOR, "这是一个用于查看资料的模拟服务。", "验证资料访问边界是否正确。", "先建立正常访问的基线，再观察编号变化后的响应。", "当前账号", "相邻账号", "知识点：对象级授权需要校验资源归属，而不只检查登录状态。\n方案点拨：以当前可访问资源为基线，改变一个对象标识后比较响应内容和授权结果，确认是否存在归属校验。\n工具建议：浏览器开发者工具、HTTP 客户端。"),
		webChallenge("011", "审阅接口", "验证隔离审阅接口的访问边界。", "medium", challengeruntime.TemplateMethodBypass, "这是一个用于审阅记录的模拟接口，正常请求只能看到公开内容。", "验证不同请求方式是否会影响审阅结果。", "先记录默认入口的响应，再比较同一入口的其他请求结果。", "普通审阅", "内部审阅", "知识点：HTTP 方法处理与访问控制一致性。\n方案点拨：先记录入口在默认方法下的响应，再只改变请求方法，比较状态码、响应内容和权限判断是否一致。\n工具建议：浏览器开发者工具、curl 或 HTTP 调试代理。"),
		attachmentChallenge("012", "伪装的语音留言", "判断语音留言文件是否与扩展名一致，并还原其中的文本线索。", "forensics", "easy", "voice-note.mp3", "audio/mpeg", "catalog/v1/012/voice-note.mp3", 145, "91b404fc241cf637d345690b4e37fa8580b9452fca00aae03380ab9d7a7574da", "flag{catalog-v2-012-audio-mask}", "知识点：文件伪装识别与常见编码判断。\n方案点拨：核对扩展名、文件头和可读文本是否一致，再根据字符集特征判断文本的表示方式。\n工具建议：file、十六进制查看器、文本编辑器、离线解码工具。"),
		attachmentChallenge("014", "下载清单", "在下载清单中定位唯一有效记录，并还原其中的完成信息。", "forensics", "easy", "exports.csv", "text/csv; charset=utf-8", "catalog/v1/014/exports.csv", 179, "d8e4e24a58d45f60f7c094fc73bb700c228b543db1d93ba13a95cb3d4649d9d7", "flag{catalog-v2-014-csv-filter}", "知识点：结构化数据筛选与编码文本识别。\n方案点拨：用多个字段缩小候选记录，再核对记录上下文与 payload 的格式特征，选择匹配的还原方式。\n工具建议：表格工具、CSV 查看器、PowerShell 或文本处理工具。"),
		attachmentChallenge("016", "事件拼图", "从事件记录中还原同一条操作链，并找到完成事件携带的信息。", "forensics", "medium", "events.jsonl", "application/x-ndjson; charset=utf-8", "catalog/v1/016/events.jsonl", 463, "e0331fda462d28411ccbbbcc1ed38ba76cf41d540b8a5cd39f79c59d00f78655", "flag{catalog-v2-016-trace-order}", "知识点：JSONL 事件关联、时间排序与状态还原。\n方案点拨：按关联标识建立同一条事件链，再恢复时间顺序，关注表示完成状态的事件及其数据字段。\n工具建议：jq、PowerShell、文本编辑器、JSON 查看器。"),
		attachmentChallenge("017", "配置对照", "对照两个环境的发布配置，找出异常新增或变化的敏感信息。", "configuration", "easy", "release-config.txt", "text/plain; charset=utf-8", "catalog/v1/017/release-config.txt", 161, "3a0bc1ba53f25fea66bd679c52ef39d4867ade1851f7ab57284a7254b96cf758", "flag{catalog-v2-017-config-diff}", "知识点：配置差异分析与敏感信息识别。\n方案点拨：对齐不同环境的同名配置，关注行为开关变化后新增或改变的敏感字段，并根据值的格式判断是否需要还原。\n工具建议：diff、文本编辑器、PowerShell、离线解码工具。"),
		attachmentChallenge("019", "多层文本", "从转发记录中恢复最终投递内容，并识别其中的多层文本变换。", "crypto", "medium", "message.txt", "text/plain; charset=utf-8", "catalog/v1/019/message.txt", 574, "528d3ca5065b6f22b86f53b96318579be6faad7b3169c29aeaf74d17c86d24ec", "flag{catalog-v2-019-layered-clue}", "知识点：多种文本编码与变换的识别、组合。\n方案点拨：先筛选 status=delivered 的记录；依次对 payload 做十六进制解码、Base64 解码、ROT13 还原和 URL 百分号解码，每完成一层都根据字符集与标记验证结果。\n工具建议：十六进制查看器、文本处理工具、离线解码工具。"),
		attachmentChallenge("020", "综合证据", "关联证据包中的网页与日志线索，找出同一请求对应的完成信息。", "misc", "medium", "evidence-pack.zip", "application/zip", "catalog/v1/020/evidence-pack.zip", 406, "a1b40eedc1b1e2781a86a5a387976637f0d3a76c71f4231f794b874581ec452e", "flag{catalog-v2-020-request-link}", "知识点：多源证据关联与字段一致性验证。\n方案点拨：分别阅读不同文件中的结构化线索，寻找可关联的共同字段，再核对匹配记录的状态和数据格式。\n工具建议：压缩包查看器、文本编辑器、Select-String、离线解码工具。"),
		attachmentChallenge("022", "双钥同文", "旧版转发服务使用两套公钥投递回执，私钥已销毁。根据公钥、投递日志和目标摘要恢复原文。协议与整数表示均在附件中说明，无需分解大整数。建议先掌握模运算与扩展欧几里得算法。", "crypto", "hard", "relay-audit.zip", "application/zip", "catalog/v1/022/relay-audit.zip", 2245, "9b0c7ba0ea1d6e7b021005eff137071799a0998f0ba51faf1130d9af114203ce", "flag{8c136fab0927e451d60aab349f25e780}", "知识点：无填充 RSA 的共模风险、同文证据关联、模逆与贝祖等式。\n步骤 1：按 case.json 的 body_sha256 和 delivered 状态关联 r-71、r-74；核对两把公钥的 n 相同，e 分别为 65537、65539 且互素。\n步骤 2：求得 -32770×65537+32769×65539=1，计算 m=(c1^(-32770)×c2^32769) mod n，负指数通过模逆处理。\n步骤 3：把 m 转为最短大端字节串，核对目标 SHA-256，并用两把公钥重新加密分别核对密文后提交原文。\n分级提示：先确认哪些记录确实是同一原文；再比较公钥参数；最后考虑能否把两个指数线性组合成 1。\n易错点：把 rejected 行当作可信密文、把十六进制当十进制、用普通除法处理负指数。\n工具建议：Python 3.11 标准库的大整数、pow、hashlib。"),
		attachmentChallenge("023", "字节迷航", "校验器仅保留可读解释器、字节码和最终状态。分析原地修改与字节运算，恢复唯一能通过原始校验器的输入。所有材料均可离线分析，无需猜测或修改校验器。建议先掌握位运算与简单脚本。", "reverse", "hard", "bytecode-checker.zip", "application/zip", "catalog/v1/023/bytecode-checker.zip", 3311, "ac3c8fb896e47fcb07b17dfcdb527bd96f4346a48ec0fc94d387fe96f4539068", "flag{9de470b1628fac503a71c08e4bf9256d}", "知识点：字节码解释器、模 256 算术、循环移位、原地数据依赖与可逆变换。\n步骤 1：阅读 vm.py，按小端头部和四字节指令解析 program.bin，识别 XOR、ADD、ROL、双字节 XOR 与 SWAP 五种语义。\n步骤 2：以 target.bin 为初态，逆序撤销所有指令；ADD 改为模 256 减法、ROL 改为循环右移，其余三种为自身逆操作，双字节 XOR 必须使用当前恢复状态。\n步骤 3：将恢复的 UTF-8 输入交给原始 vm.py，确认输出 accepted 且正向执行结果逐字节等于 target.bin。\n分级提示：先列出每个操作是否丢失信息；再思考应先撤销哪一条指令；最后跟踪两个相邻字节在原地 XOR 时的依赖。\n易错点：只倒转轮次、不倒转指令；将右移当作循环右移；减法忘记取模；用最终状态代替逐步恢复状态。\n工具建议：Python 3.11 标准库的 struct、bytearray 与十六进制查看器。"),
		attachmentChallenge("024", "提交之前", "从检查点和乱序事务日志中恢复导出时刻的有效密钥页，解开回执。需要处理重复记录、交错事务和提交边界；附件明确给出教学日志与封装格式。建议先掌握事务可见性、二进制数据与脚本处理。", "forensics", "hard", "journal-recovery.zip", "application/zip", "catalog/v1/024/journal-recovery.zip", 2356, "a85d01573d0677806eea97c43829bb7d5e17054cf8e7b5c30e4e01ac3cd341e9", "flag{ab740d26f391805ec6b9e42a15d0378f}", "知识点：日志去重、事务原子性、提交时刻可见性、覆盖与异或补丁的重放。\n步骤 1：按 lsn 去重并排序，在 at_lsn=116 处截断；关联 BEGIN、PATCH 与 COMMIT.writes，确认 A、B、E 完整提交，C 已中止、D 尚未提交、F 在导出之后。\n步骤 2：从 snapshot.bin 出发，按提交序号 106、110、116 原子应用 A、B、E 的补丁；区分 set 与 xor，验证恢复页的 key_sha256。\n步骤 3：按 README 的密钥页、nonce 与四字节大端计数器生成 SHA-256 密钥流，逐字节异或回执密文，核对 plain_sha256 后提交原文。\n分级提示：日志里出现修改是否就代表它已生效；哪些提交在导出时刻之前；先核对密钥页摘要，再分析封装。\n易错点：重复应用同一 PATCH、按 PATCH 而非 COMMIT 顺序修改公开状态、纳入迟到提交、混淆十六进制文本和原始字节。\n工具建议：Python 3.11 标准库的 json、hashlib、bytearray。"),
	}
}

// Install only the new exercises on existing databases, preserving all other
// current catalog revisions and the historical snapshots they may reference.
func installAdvancedContainerChallenges(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		owner, err := containerCatalogOwner(tx)
		if err != nil {
			return err
		}
		for _, item := range containerCatalogV3() {
			switch item.code {
			case "022", "023", "024":
				if err := upsertContainerCatalogChallenge(tx, owner, item); err != nil {
					return fmt.Errorf("install advanced challenge %s: %w", item.code, err)
				}
			}
		}
		return nil
	})
}
