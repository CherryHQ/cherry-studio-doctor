;(() => {
  const I18N = {
    zh: {
      brandSub: '本地修复服务',
      connecting: '连接中',
      connected: '已连接',
      disconnected: '已断开',
      menu: '菜单',
      quit: '关闭 Doctor 服务',
      quitConfirm: '关闭后此页面将无法继续使用。确定关闭？',
      steps: { diagnose: '诊断', model: '模型', confirm: '确认', repair: '修复', verify: '验证' },
      startTitle: 'Cherry Studio Doctor',
      startBody:
        'Doctor 会在本机检查数据库、日志与启动配置，并在需要时调用你已配置的模型给出最小修复。修复前会先创建备份，验证失败会自动回滚。',
      start: '开始诊断',
      launchReason: 'Cherry Studio 启动时报告的问题：',
      noticeTitle: '使用须知',
      noticeSub: '数据与风险告知',
      noticeLink: '使用须知与数据风险',
      noticeConsentBefore: '点击“开始诊断”即表示你已了解',
      noticeConsentAfter: '。',
      noticeClose: '关闭',
      noticeDismiss: '知道了',
      noticeItems: [
        {
          title: 'Doctor 是什么',
          text: '应用外修复工具。当 Cherry Studio 无法启动或数据异常时，它在本地诊断数据、创建备份、执行修复，并验证应用能否重新启动。'
        },
        {
          title: '会读取什么',
          text: '用户数据目录中的数据库、日志、启动配置和恢复日志，以及路径、进程占用、文件权限、可用空间等系统信息。诊断阶段只读。'
        },
        {
          title: '哪些数据会离开本机',
          text: '只有使用 AI 修复时，Doctor 才会把诊断结果和模型读取的文件内容、查询结果发送给你选择的模型服务，发送前会替换其中的 API Key。如果修复仍未成功，Doctor 会询问是否上传脱敏诊断包；只有你明确勾选并点击上传后，才会把修复报告、检查发现、运行环境、修复步骤和备份校验值发送给 Cherry Studio 团队，密钥会被移除。当应用安装缺失或损坏、版本元数据损坏、数据库由更新版本迁移时，Doctor 会自动从官方发布源下载 Cherry Studio 安装包。除此之外，Doctor 不会上传数据，也不会在修复时下载其他程序。'
        },
        {
          title: '会修改什么',
          text: '开始诊断时，Doctor 可能启动 Cherry Studio 一次以确认能否正常运行（从启动失败界面打开时会跳过这一步）。需要修复时，会先创建备份（默认标准备份），然后可能修改数据库内容或文件权限、回滚残留日志或 WAL、结束占用数据库的进程，或恢复未完成的备份替换。AI 只在沙盒副本上操作，由 Doctor 校验后写入；验证时会再次启动 Cherry Studio。清理临时文件时默认保留备份。如果你明确勾选启用通用兜底，且标准修复仍无法解决，Doctor 会让通用智能体在用户数据的隔离副本中运行 shell 命令并修改文件；只有校验通过的副本改动才会写入，写入前会记录可回滚快照。通用 shell 使用当前用户权限，并非操作系统级沙箱。'
        },
        {
          title: '风险与限制',
          text: 'AI 可能判断错误，修复不保证成功。回滚会恢复到备份时的状态，之后产生的改动会丢失；日志或 WAL 恢复可能丢弃只存在于损坏 WAL 中的事务；结束进程可能丢失未保存内容；备份范围外的文件无法恢复。启用通用兜底后，shell 命令以当前用户权限运行，可能访问副本之外的文件，副本之外的改动不会自动应用或回滚。请先退出 Cherry Studio，不要删除备份。'
        }
      ],
      healthyTitle: 'Cherry Studio 可以正常启动',
      healthyDesc: '启动检查已通过，没有发现需要修复的启动问题。',
      healthyContinue: '仍然检查并修复',
      backupOpen: '从备份中恢复',
      backupPreviewTitle: '从备份恢复预览',
      backupSub: '先只读校验，恢复前需要确认',
      backupIntro:
        '选择一个 Cherry Studio 备份 ZIP，Doctor 会检查格式、数据库完整性和迁移链，并显示恢复会覆盖的内容。',
      backupDirectory: '本地备份目录',
      backupNotConfigured: '未配置或无法读取',
      backupNoFiles: '配置的目录中没有备份 ZIP。你可以在下面输入任意备份文件的完整路径。',
      backupPathPlaceholder: '备份 ZIP 的完整路径',
      backupInspect: '校验并预览',
      backupClose: '关闭',
      backupReading: '正在校验备份…',
      backupReady: '这个备份通过了只读校验，可以继续恢复。',
      backupBlocked: '这个备份不能直接恢复。',
      backupReadOnly: '只读预览：尚未修改任何数据。',
      backupNext: '恢复执行会先创建恢复前归档，失败时自动还原。',
      backupFormat: '备份格式',
      backupCreated: '创建时间',
      backupEntries: '条目',
      backupUncompressed: '解压后',
      backupDatabase: '数据库',
      backupChain: '迁移链',
      backupMigrations: '迁移记录',
      backupTopics: '会话',
      backupMessages: '消息',
      backupCurrent: '当前数据',
      backupWarnings: '提示',
      backupBlockers: '阻断项',
      backupNoPath: '请输入备份文件的完整路径',
      backupFailed: '无法读取备份',
      backupQuickCheck: '快速检查',
      backupFileSize: '文件大小',
      backupModified: '修改时间',
      backupChainUnchecked: '未比较',
      backupChainPrefix: '一致前缀',
      backupChainFork: '链不一致',
      backupChainAhead: '备份较新',
      backupChainRepairable: '恢复时修复',
      backupFull: '完整备份',
      backupSlim: '精简备份',
      backupNoDatabase: '备份中没有数据库',
      backupRestoreTitle: '恢复这个备份',
      backupRestoreWarning:
        '恢复会替换当前数据库、缓存、IndexedDB 和 Local Storage。Doctor 会先创建恢复前归档；数据库完整性检查或启动验证失败时会自动还原。风险由你自担。',
      backupRestorePhrase: '输入“恢复”以确认',
      backupRestoreButton: '恢复并验证启动',
      backupRestoring: '正在恢复并验证启动…',
      backupRestoreRepairNote: '这个备份的迁移记录与应用不一致，但数据库结构匹配；Doctor 会先重写迁移记录，再验证启动。',
      backupRestored: '恢复完成，Cherry Studio 已通过启动验证。',
      backupRestoreSkipped: '恢复完成；启动验证未启用。',
      backupLedgerRepaired: '恢复过程中已重写迁移记录，使其与当前安装的应用一致。',
      backupRestoredNote: '恢复已完成；上方恢复前归档包含被替换的数据。',
      backupCurrentBefore: '恢复前的数据',
      backupRestoreFailed: '恢复失败',
      backupRestoreRolledBack: '已还原到恢复前的数据。',
      backupRestoreArchive: '恢复前归档',
      backupRestoreReplaced: '已替换',
      backupRestoreMismatch: '确认文字不匹配',
      findingsTitle: '诊断结果',
      findingsDesc: '以下问题来自数据库、恢复日志与近期错误日志的只读检查。',
      noFindings: '没有发现明显问题。',
      findingsProblems: '发现的问题',
      findingsPassed: '已通过的检查（{count}）',
      modelTitle: '修复模型',
      modelDesc:
        'Doctor 会加载每个已启用服务商的模型列表，按规则排序并验证工具调用能力，自动选择第一个可用的模型；你也可以手动切换到其他模型。',
      manualTitle: '手动填写服务商和模型',
      manualDesc:
        '填写服务商和模型后，Doctor 会验证接口和工具调用能力；通过后会自动选中。已知服务商会使用默认接口地址，本地服务的 API Key 可以留空。',
      manualProvider: '服务商',
      manualProviderPlaceholder: '例如 deepseek、openai 或自定义名称',
      manualModel: '模型 ID',
      manualModelPlaceholder: '例如 deepseek-chat',
      manualBaseUrl: 'Base URL（可选）',
      manualBaseUrlPlaceholder: 'https://api.deepseek.com',
      manualApiKey: 'API Key（可选）',
      manualApiKeyPlaceholder: '本地服务可留空',
      manualSubmit: '验证并使用',
      manualTesting: '验证中',
      manualRequired: '请填写服务商和模型',
      recommend: '推荐',
      validated: '已验证',
      failed: '不可用',
      unvalidated: '未检测',
      test: '检测',
      testing: '检测中',
      price: '价格',
      context: '上下文',
      noCandidates: '没有找到可用的模型供应商与 API Key。请先在 Cherry Studio 中配置一个模型，或在下方手动填写服务商和模型。',
      noModelTitle: '还缺一个可用的模型',
      noModelDesc:
        'Doctor 需要调用一个模型来生成修复方案。请在下方填写服务商和模型；也可以先在 Cherry Studio 中添加模型与 API Key，再回到这里重新诊断。如果 Cherry Studio 打不开，可以先打开数据目录检查配置。',
      retryDiagnosis: '重新诊断',
      recoveryModelTitle: '这次修复不需要模型',
      recoveryModelDesc:
        '旧数据库仍保存在磁盘上，修复步骤是固定的：先备份，再把旧数据库复制回原位。不会调用任何模型，也不需要 API Key。',
      recoveryTitle: '恢复中断的备份恢复',
      recoveryDesc:
        '上次“恢复备份”在替换数据库时中断：旧数据库仍保存在旁边，Cherry Studio 因此无法启动。Doctor 会按固定步骤把旧数据库放回原位，并停用未完成的恢复记录。',
      recoveryAside: '旧数据库位置',
      recoveryJournal: '未完成恢复的状态',
      recoveryBackupHint: '开始前会把恢复记录和旧数据库快照备份到：',
      recoveryProgress: '正在把旧数据库放回原位',
      busyModelTitle: '这次清理不需要模型',
      busyModelDesc:
        'Cherry Studio 无法启动时，仍有进程打开着数据库。结束这些进程即可解除占用；Doctor 不会修改数据库，也不需要模型或 API Key。',
      busyTitle: '数据库被占用',
      busyDesc:
        '以下进程仍打开着 Cherry Studio 数据库，导致应用无法启动。确认后，Doctor 会先请它们正常退出，必要时再强制结束。',
      busyHolders: '占用数据库的进程',
      busyBlockedDesc:
        '有进程占用数据库，其中一些不属于 Cherry Studio。Doctor 无法结束它们，需要你先手动关闭。',
      busyForeign: '这些进程不属于 Cherry Studio，Doctor 不会结束它们。请先手动关闭，然后重新诊断。',
      busyPartial: '当前系统无法准确判断哪个进程打开了数据库，Doctor 会结束下列 Cherry Studio 进程后再检查占用。',
      busyProgress: '正在结束占用数据库的进程',
      permModelTitle: '这次修复不需要模型',
      permModelDesc:
        '数据库文件被设为只读，导致 Cherry Studio 无法写入。Doctor 只会恢复文件的可写权限，不会修改数据库内容，也不需要模型或 API Key。',
      permTitle: '数据库文件是只读的',
      permDesc:
        '以下文件无法写入，Cherry Studio 因此无法完成启动。确认后，Doctor 只会清除只读状态，不改动文件内容。',
      permFiles: '无法写入的数据库文件',
      permBlockedDesc: '部分只读文件属于其他用户，Doctor 无法修改。',
      permBlocked: '请先自行调整这些文件的所有者或权限，然后重新诊断。',
      permImmutable: '已锁定',
      permReadOnly: '只读',
      journalModelTitle: '这次修复不需要模型',
      journalModelDesc:
        '数据库存在未完成的日志或 WAL，导致 Cherry Studio 无法打开。Doctor 会让 SQLite 自行回滚或重放，并在开始前按字节备份数据库文件，不需要模型或 API Key。',
      fixedModelTitle: '这次修复不需要模型',
      fixedModelDesc:
        'Doctor 发现可以用固定步骤修复的问题：迁移记录与应用内置迁移不一致，或上次会话残留了运行中的任务。修复不需要模型或 API Key，开始前会创建备份，验证失败时自动恢复原始数据。',
      installModelTitle: '这次修复不需要模型',
      installModelDesc:
        'Cherry Studio 安装缺失、可执行文件损坏、版本元数据损坏，或数据库由更新版本迁移时，Doctor 可以直接从官方发布源下载正确版本并替换安装。不会调用模型，也不需要 API Key。',
      installTitle: '安装或修复 Cherry Studio',
      installDesc:
        'Doctor 会下载官方最新稳定版，校验大小与 SHA-512，校验 macOS 签名后先备份已安装的应用，再替换安装；启动验证失败会自动恢复原应用和用户数据。',
      installTarget: '安装位置',
      installCurrent: '当前版本',
      installVersion: '将安装版本',
      installFeed: '发布源',
      installBackup: '原应用备份',
      installUnavailable: '无法自动安装',
      installProgress: '正在下载、校验并安装 Cherry Studio',
      riskDescInstall: '修复会下载并替换已安装的 Cherry Studio 应用。请确认你理解风险，然后开始修复。',
      riskScopeInstall:
        '校验 SHA-512 与签名后才替换；替换前会先备份原应用和用户数据，启动验证失败时自动恢复原应用和数据。',
      resultInstallDetail: '官方版本已通过校验和启动验证，原应用与数据备份已保留，可随时回滚。',
      journalTitle: '数据库日志未完成',
      journalDesc:
        '以下残留文件让数据库处于未完成状态。确认后，Doctor 会先按字节备份，再让 SQLite 回滚日志或重放 WAL，并校验完整性。',
      journalFiles: '残留的数据库文件',
      journalKindJournal: '回滚日志',
      journalKindWal: 'WAL',
      journalKindShm: 'WAL 索引',
      journalProgress: '正在回收数据库日志',
      resultJournalDetail:
        '数据库文件已回收并通过完整性检查，Cherry Studio 重启验证通过。修复前的文件已按字节备份，可随时回滚。',
      riskDescJournal:
        '修复会改变数据库文件的状态，并可能丢弃只存在于损坏 WAL 中的已提交事务。开始前会按字节备份，请确认你理解风险。',
      riskScopeJournal:
        'Doctor 只让 SQLite 回滚日志、重放或丢弃 WAL，并在校验失败时自动恢复原始文件；不会重建数据库。',
      permProgress: '正在清除数据库文件的只读状态',
      resultPermDetail:
        '数据库文件已恢复可写，Cherry Studio 已重新启动并通过验证。文件内容没有被修改。',
      riskDescPerm: '修复会调整数据库文件的读写权限。请确认你理解风险，然后开始修复。',
      riskScopePerm: 'Doctor 只会清除只读状态，并记录原始权限用于回滚，不会修改数据库内容。',
      resultBusyDetail:
        '占用数据库的进程已结束，Cherry Studio 已重新启动并通过验证。数据库文件没有被修改。',
      finishBusy: '完成并关闭页面',
      riskDescBusy: '清理会结束正在运行的 Cherry Studio 进程。请确认你理解风险，然后开始清理。',
      riskScopeBusy: '结束进程会关闭 Cherry Studio，未保存的内容可能丢失。Doctor 不会修改数据库文件。',
      backupTitle: '备份范围',
      backupDesc: '选择修复前要保留的数据范围。确认后开始修复时，第一步就是创建备份。',
      backupDest: '备份位置',
      backupSize: '备份大小',
      backupTime: '创建时间',
      backedUp: '已备份',
      backupWillCreate: '开始修复后会先在这里创建备份：',
      modeFull: '完整备份',
      modeFullDesc: '数据、运行时、最近日志与启动配置',
      modeDb: '标准备份',
      modeDbDesc: '数据库、启动配置与最近日志',
      modeMinimal: '仅数据库',
      modeMinimalDesc: '只包含数据库快照，恢复选项更少',
      riskTitle: '风险确认',
      riskDesc: '修复会修改数据库。请确认你理解风险，然后开始修复。',
      riskScope: '修复会写入数据库。若验证失败，Doctor 会自动回滚到上面的备份。',
      riskDescFixed: '修复会重写迁移记录或取消中断的任务。请确认你理解风险，然后开始修复。',
      riskScopeFixed: 'Doctor 只修改迁移记录或任务状态；开始前会创建备份，验证失败时会自动恢复原始数据。',
      generalOptIn: '标准修复失败后启用通用兜底（在用户数据的隔离副本中运行 shell，使用当前用户权限）',
      riskDescGeneral:
        '启用通用兜底后，标准修复失败时会在用户数据副本中运行 shell 命令并修改文件。命令使用当前系统用户权限，不是操作系统级沙箱。请确认你理解风险后开始修复。',
      riskScopeGeneral:
        '只有工作副本中的改动会在数据库校验后写入，并记录可回滚快照；验证失败会自动恢复。副本之外直接执行的命令不会被应用或回滚。',
      startRepair: '确认并开始修复',
      prevStep: '上一步',
      nextStep: '下一步',
      progressTitle: '正在修复',
      progressDesc: '修复过程会自动校验并保护数据，失败时会自动恢复；你也可以随时取消。',
      progressStage: '阶段 {index}/{total}',
      progressElapsed: '已用 {time}',
      progressWaiting: '正在等待 Cherry Studio 退出',
      progressDiagnosing: '正在诊断数据',
      progressValidating: '正在验证模型',
      progressBackingUp: '正在创建数据备份',
      progressRepairing: '修复助手正在分析和处理数据',
      progressVerifying: '正在验证 Cherry Studio 能否启动',
      techLog: '技术详情',
      cancelRepair: '取消修复',
      cancelConfirm: '停止修复？如果已经写入改动，Doctor 会先回滚到修复前的备份。',
      activityEmpty: '等待开始…',
      resultOk: '修复成功',
      resultOkDetail: 'Cherry Studio 已重新启动并通过验证，修复结果已写入数据库，现在可以正常使用。',
      resultGeneralDetail:
        '通用兜底修复已应用并通过启动验证，应用前的快照与备份已保留，可随时回滚。',
      resultRecoveryDetail:
        '已把恢复前的数据库放回原位，Cherry Studio 已重新启动并通过验证。未完成的恢复记录已停用，原来的备份包仍保留。',
      resultBad: '修复未完成',
      resultBadDetail: '修复没有写入任何数据，你的数据保持原样。可以下载报告后稍后再试。',
      resultRolled: '已回滚',
      resultRolledDetail: '修复未通过验证，数据库已恢复到修复前的备份，你的数据是完整的。',
      resultManualRolledDetail: '已按你的要求回滚到修复前的备份，你的数据是完整的。',
      resultRollbackFailed: '回滚没有完成',
      resultRollbackFailedDetail:
        '自动回滚失败，当前数据可能仍处于被修改的状态。请先下载报告并打开数据目录，在确认数据恢复前不要继续使用 Cherry Studio。',
      resultCancelled: '修复已取消',
      resultCancelledDetail: '已按你的要求停止，没有写入任何数据。',
      uploadTitle: '上传诊断信息',
      uploadDesc:
        '修复没有成功。你可以把 Doctor 的脱敏诊断信息发送给 Cherry Studio 团队，帮助我们定位问题。只有勾选并点击上传后才会发送。',
      uploadIncludes:
        '包含：修复报告、检查发现、Doctor 运行环境（版本、系统、语言）、修复步骤与结果、备份校验值（SHA-256）。报告可能包含本地路径和错误信息；密钥与令牌会被移除，用户主目录会替换为 ~。',
      uploadExcludes: '不包含：数据库内容、聊天记录、应用日志原文或账户令牌。',
      uploadConsent: '我已阅读并同意上传上述诊断信息',
      uploadButton: '上传诊断信息',
      uploadRetry: '重试上传',
      uploading: '正在上传…',
      uploadDone: '已上传。报告编号：{{id}}',
      uploadView: '查看报告',
      uploadLocalHint: '你也可以随时下载本地报告；不点击上传就不会发送任何内容。',
      reason: '原因',
      conclusion: '结论',
      summary: '模型结论',
      details: '技术详情',
      moreModels: '更多服务商模型（{count}）',
      activityWork: '正在处理',
      activityFailed: '未完成',
      modelOk: '模型检测通过',
      modelBad: '模型不可用',
      activityError: '修复过程遇到问题',
      modelReasons: {
        auth: '密钥无效或没有模型权限',
        timeout: '连接超时',
        empty: '模型没有返回有效内容',
        missing: '服务商没有提供这个模型',
        tool: '模型不支持所需的工具调用',
        generic: '未通过可用性检测'
      },
      activityTitle: '诊断与模型检测',
      activityDesc: '诊断过程只读取数据；检测模型时不会修改任何文件。',
      activitySteps: {
        list_files: '已检查数据目录',
        read_file: '已读取配置文件',
        search_logs: '已分析启动日志',
        sqlite_read: '已核对数据库内容',
        sqlite_exec: '已修正数据库记录',
        write_sandbox_file: '已准备修复脚本',
        write_workspace_file: '已修改工作区文件',
        delete_workspace_file: '已删除工作区文件',
        run_shell: '已执行终端命令',
        commit_fix: '修复已应用',
        finish: '已总结修复结果'
      },
      report: '下载报告',
      openBackup: '打开备份位置',
      openData: '打开数据目录',
      launchApp: '打开 Cherry Studio',
      finish: '保留备份并关闭页面',
      launchFailed: '未能启动 Cherry Studio',
      rollback: '回滚到备份',
      rollbackConfirm: '将用修复前的备份覆盖当前数据库，并隔离当前文件。继续？',
      cleanup: '清理文件',
      cleanupConfirm: '清理沙箱与临时文件？备份会保留。',
      cleanupDone: '清理完成',
      database: '数据库',
      backupArchive: '备份文件',
      sha: 'SHA-256',
      modelUsed: '使用模型',
      phase: '阶段',
      requestFailed: '请求失败',
      authFailed: '访问令牌无效，请从 Doctor 启动时输出的链接重新打开页面。',
      closedTitle: 'Doctor 服务已关闭',
      closedDesc: '此页面已停止更新，可以直接关闭。',
      issueCategories: {
        'database-missing': '数据库不存在',
        'database-empty': '数据库为空文件',
        'wal-orphan': '孤立的 WAL 日志',
        'database-corrupt': '数据库完整性检查失败',
        'database-integrity': '数据库完整性检查通过',
        migrations: '迁移记录',
        'migration-drift': '迁移表缺失',
        'database-unopenable': '数据库无法打开',
        'restore-journal': '未完成的恢复日志',
        'restore-stranded': '中断的备份恢复',
        'database-busy': '数据库被其他进程占用',
        'database-readonly': '数据库文件只读',
        'database-journal': '数据库日志未完成',
        'logs-fatal': '日志中的致命错误',
        'data-unwritable': '数据目录不可写',
        'disk-space': '磁盘空间不足',
        'backup-metadata': '备份元数据无效',
        'backup-version': '备份格式不支持',
        'backup-resource': '备份资源不完整',
        'backup-database': '备份数据库不可用',
        'backup-integrity': '备份数据库完整性检查',
        'backup-migrations': '备份迁移记录',
        'backup-chain': '备份迁移链',
        'backup-schema': '备份结构检查',
        'backup-platform': '跨平台恢复',
        'backup-age': '备份时间',
        'backup-journal': '备份中的恢复日志',
        'backup-sidecar': '备份中的数据库旁文件',
        'backup-paths': '备份中的异常路径',
        'restore-complete': '备份已恢复',
        'migration-ledger': '迁移记录不一致',
        'job-interrupted': '中断的任务',
        'app-install': '安装缺失或损坏',
        'startup-ok': '启动正常',
        'no-issues': '未发现明显问题'
      },
      phases: {
        init: '等待开始',
        waiting: '等待 Cherry Studio 退出',
        diagnosing: '正在诊断',
        validating: '正在验证模型',
        ready: '可以开始修复',
        'backing-up': '正在备份',
        repairing: '正在修复',
        verifying: '正在验证启动',
        succeeded: '修复成功',
        failed: '修复失败',
        'rolled-back': '已回滚'
      }
    },
    en: {
      brandSub: 'Local repair service',
      connecting: 'Connecting',
      connected: 'Connected',
      disconnected: 'Disconnected',
      menu: 'Menu',
      quit: 'Stop Doctor service',
      quitConfirm: 'The page stops working after you stop the service. Continue?',
      steps: {
        diagnose: 'Diagnose',
        model: 'Model',
        confirm: 'Confirm',
        repair: 'Repair',
        verify: 'Verify'
      },
      startTitle: 'Cherry Studio Doctor',
      startBody:
        'Doctor inspects the database, logs, and boot configuration on this machine and, when needed, asks one of your configured models for the smallest safe fix. It creates a backup first and rolls back automatically if verification fails.',
      start: 'Start diagnosis',
      launchReason: 'Cherry Studio reported this startup problem:',
      noticeTitle: 'Before you start',
      noticeSub: 'Data use and risk notice',
      noticeLink: 'data use and risk notice',
      noticeConsentBefore: ' Starting the diagnosis means you have read the ',
      noticeConsentAfter: '.',
      noticeClose: 'Close',
      noticeDismiss: 'Got it',
      noticeItems: [
        {
          title: 'What Doctor is',
          text: 'An out-of-app repair tool. When Cherry Studio cannot start or its data is damaged, it diagnoses the data locally, creates a backup, performs the repair, and verifies that the app starts again.'
        },
        {
          title: 'What it reads',
          text: 'The database, logs, boot configuration, and restore journal in your user data directory, plus system details such as paths, process locks, file permissions, and free space. Diagnosis is read-only.'
        },
        {
          title: 'What leaves this machine',
          text: 'Only when you use AI repair does Doctor send the diagnosis and the file contents or query results the model reads to the model service you choose, with API keys replaced before sending. If the repair still does not succeed, Doctor asks whether to upload a redacted diagnostics bundle; only after you explicitly tick the box and click upload does it send the repair report, findings, runtime details, steps, and backup checksum to the Cherry Studio team, with keys removed. When the app is missing or damaged, version metadata is corrupt, or the database was migrated by a newer version, Doctor downloads the Cherry Studio installer from the official release feed. Apart from those cases, Doctor uploads nothing and downloads nothing during repair.'
        },
        {
          title: 'What it changes',
          text: 'During diagnosis, Doctor may start Cherry Studio once to confirm it runs (skipped when Doctor is opened from the startup-failure screen). When a repair is needed, a backup is created first (standard by default); the repair may then change database contents or file permissions, roll back a leftover journal or WAL, end processes holding the database, or finish an interrupted backup swap. The AI works only on a sandbox copy, and Doctor applies the result after verification; verification restarts Cherry Studio. Cleaning up temporary files keeps the backup. If you explicitly opt in to the general fallback and standard repair still cannot resolve the problem, Doctor lets the general agent run shell commands and edit files in an isolated copy of your user data; only validated copy changes are applied, after recording a rollback snapshot. The general shell runs with your current user permissions and is not an OS-level sandbox.'
        },
        {
          title: 'Risks and limits',
          text: 'The AI can be wrong, and repair is not guaranteed. Rollback restores the backup, so changes made after it are lost; journal or WAL recovery may discard transactions that existed only in a damaged WAL; ending processes may lose unsaved work; files outside the backup scope cannot be restored. With the general fallback enabled, shell commands run with your current user permissions and may access files outside the copy; changes made directly outside the copy are neither applied nor rolled back. Quit Cherry Studio first and do not delete the backup.'
        }
      ],
      healthyTitle: 'Cherry Studio starts normally',
      healthyDesc: 'The startup check passed and found no startup problem to repair.',
      healthyContinue: 'Check and repair anyway',
      backupOpen: 'Restore from backup',
      backupPreviewTitle: 'Backup restore preview',
      backupSub: 'Validated first; restoring needs confirmation',
      backupIntro:
        'Choose a Cherry Studio backup ZIP. Doctor checks its format, database integrity, and migration chain, and shows what a restore would replace.',
      backupDirectory: 'Local backup directory',
      backupNotConfigured: 'Not configured or unreadable',
      backupNoFiles: 'No backup ZIP files were found in the configured directory. You can enter the full path of any backup below.',
      backupPathPlaceholder: 'Full path to a backup ZIP',
      backupInspect: 'Validate and preview',
      backupClose: 'Close',
      backupReading: 'Validating backup…',
      backupReady: 'This backup passed the read-only checks and can be restored.',
      backupBlocked: 'This backup cannot be restored as-is.',
      backupReadOnly: 'Read-only preview: nothing has been changed.',
      backupNext: 'Restoring creates a recovery archive first and puts the previous data back on failure.',
      backupFormat: 'Backup format',
      backupCreated: 'Created',
      backupEntries: 'Entries',
      backupUncompressed: 'Uncompressed',
      backupDatabase: 'Database',
      backupChain: 'Migration chain',
      backupMigrations: 'Migrations',
      backupTopics: 'Topics',
      backupMessages: 'Messages',
      backupCurrent: 'Current data',
      backupWarnings: 'Notes',
      backupBlockers: 'Blockers',
      backupNoPath: 'Enter the full path of a backup file',
      backupFailed: 'Could not read the backup',
      backupQuickCheck: 'Quick check',
      backupFileSize: 'File size',
      backupModified: 'Modified',
      backupChainUnchecked: 'Not compared',
      backupChainPrefix: 'Matches prefix',
      backupChainFork: 'Diverges',
      backupChainAhead: 'Newer than app',
      backupChainRepairable: 'Repairable',
      backupFull: 'Full backup',
      backupSlim: 'Slim backup',
      backupNoDatabase: 'The backup has no database',
      backupRestoreTitle: 'Restore this backup',
      backupRestoreWarning:
        'Restoring replaces the current database, cache, IndexedDB, and Local Storage. Doctor creates a recovery archive first and puts the previous data back if the integrity check or startup verification fails. You carry the risk.',
      backupRestorePhrase: 'Type RESTORE to confirm',
      backupRestoreButton: 'Restore and verify startup',
      backupRestoring: 'Restoring and verifying startup…',
      backupRestoreRepairNote:
        "This backup's migration ledger diverges, but its schema matches. Doctor rewrites the ledger before startup verification.",
      backupRestored: 'Restore complete. Cherry Studio stayed running.',
      backupRestoreSkipped: 'Restore complete. Startup verification was disabled.',
      backupLedgerRepaired: 'The migration ledger was rewritten to match the installed app during the restore.',
      backupRestoredNote: 'Restore complete. The recovery archive above holds the replaced data.',
      backupCurrentBefore: 'Data before restore',
      backupRestoreFailed: 'Restore failed',
      backupRestoreRolledBack: 'The previous data was put back.',
      backupRestoreArchive: 'Recovery archive',
      backupRestoreReplaced: 'Replaced',
      backupRestoreMismatch: 'The confirmation text does not match',
      findingsTitle: 'Findings',
      findingsDesc: 'Read-only checks against the database, restore journal, and recent error logs.',
      noFindings: 'No obvious problems were found.',
      findingsProblems: 'Problems found',
      findingsPassed: 'Checks passed ({count})',
      modelTitle: 'Repair model',
      modelDesc:
        "Doctor loads each enabled provider's model list, ranks them, validates tool calling, and picks the first working model automatically. You can still switch manually.",
      manualTitle: 'Enter a provider and model manually',
      manualDesc:
        'Doctor checks the endpoint and tool calling before selecting it. Known providers use their default endpoint; local services can leave the API key empty.',
      manualProvider: 'Provider',
      manualProviderPlaceholder: 'e.g. deepseek, openai, or a custom name',
      manualModel: 'Model ID',
      manualModelPlaceholder: 'e.g. deepseek-chat',
      manualBaseUrl: 'Base URL (optional)',
      manualBaseUrlPlaceholder: 'https://api.deepseek.com',
      manualApiKey: 'API key (optional)',
      manualApiKeyPlaceholder: 'Leave empty for local services',
      manualSubmit: 'Validate and use',
      manualTesting: 'Validating',
      manualRequired: 'Enter a provider and model',
      recommend: 'Recommended',
      validated: 'Validated',
      failed: 'Unavailable',
      unvalidated: 'Not tested',
      test: 'Test',
      testing: 'Testing',
      price: 'Price',
      context: 'Context',
      noCandidates: 'No enabled provider with an API key was found. Configure a model in Cherry Studio, or enter a provider and model manually below.',
      noModelTitle: 'A usable model is still missing',
      noModelDesc:
        'Doctor needs a model to draft a fix. Enter a provider and model below, or add one in Cherry Studio and diagnose again. If Cherry Studio cannot start, open the data folder to check the configuration first.',
      retryDiagnosis: 'Diagnose again',
      recoveryModelTitle: 'No model is needed for this repair',
      recoveryModelDesc:
        'The previous database is still on disk, so the fix is a fixed sequence: back up, then copy the previous database back into place. No model or API key is used.',
      recoveryTitle: 'Recover the interrupted restore',
      recoveryDesc:
        'The last backup restore stopped while swapping the database. The previous database is still parked beside the live slot, so Cherry Studio refuses to start. Doctor puts it back with fixed steps and disables the unfinished restore record.',
      recoveryAside: 'Previous database',
      recoveryJournal: 'Unfinished restore state',
      recoveryBackupHint: 'Before touching anything, the restore record and a database snapshot are backed up here:',
      recoveryProgress: 'Putting the previous database back in place',
      busyModelTitle: 'No model is needed for this cleanup',
      busyModelDesc:
        'A process still has the Cherry Studio database open, which blocks startup. Ending it releases the database; Doctor does not modify the database and needs no model or API key.',
      busyTitle: 'The database is in use',
      busyDesc:
        'These processes still have the Cherry Studio database open, so the app cannot start. After you confirm, Doctor asks them to exit and forces the ones that ignore the request.',
      busyHolders: 'Processes holding the database',
      busyBlockedDesc:
        'Processes hold the database, and some of them are not Cherry Studio. Doctor will not end those, so close them first.',
      busyForeign: 'These processes are not Cherry Studio, so Doctor will not end them. Close them, then diagnose again.',
      busyPartial: 'This system cannot reliably attribute the open files to processes, so Doctor ends the Cherry Studio processes below and then checks the lock again.',
      busyProgress: 'Ending the processes that hold the database',
      permModelTitle: 'No model is needed for this repair',
      permModelDesc:
        'The database files are read-only, so Cherry Studio cannot write to them. Doctor only restores write permission without changing the database contents and needs no model or API key.',
      permTitle: 'The database files are read-only',
      permDesc:
        'These files cannot be written, so Cherry Studio cannot finish starting. After you confirm, Doctor only clears the read-only state and leaves the file contents untouched.',
      permFiles: 'Database files that cannot be written',
      permBlockedDesc: 'Some read-only files belong to another user, so Doctor cannot change them.',
      permBlocked: 'Adjust the owner or permissions of these files yourself, then diagnose again.',
      permImmutable: 'Locked',
      permReadOnly: 'Read-only',
      journalModelTitle: 'No model is needed for this repair',
      journalModelDesc:
        'An unfinished journal or WAL is preventing Cherry Studio from opening the database. Doctor lets SQLite roll it back or replay it, after copying the database files byte-for-byte. No model or API key is used.',
      fixedModelTitle: 'No model is needed for this repair',
      fixedModelDesc:
        'Doctor found a problem it fixes with fixed steps: the migration ledger does not match the migrations bundled with the app, or the previous session left jobs marked running. No model or API key is used; a backup is created first and the original data is restored if verification fails.',
      installModelTitle: 'No model is needed for this repair',
      installModelDesc:
        'When the Cherry Studio installation is missing or damaged, its version metadata is corrupt, or the database was migrated by a newer version, Doctor downloads the correct release from the official feed and replaces the app. No model or API key is used.',
      installTitle: 'Install or repair Cherry Studio',
      installDesc:
        'Doctor downloads the latest stable official release, verifies its size and SHA-512 and macOS signature, backs up the installed app, and swaps it into place. If startup verification fails, the previous app and data are restored.',
      installTarget: 'Install location',
      installCurrent: 'Installed version',
      installVersion: 'Version to install',
      installFeed: 'Release feed',
      installBackup: 'Previous app backup',
      installUnavailable: 'Automatic installation unavailable',
      installProgress: 'Downloading, verifying, and installing Cherry Studio',
      riskDescInstall:
        'The repair downloads and replaces the installed Cherry Studio app. Confirm that you understand the risk, then start the repair.',
      riskScopeInstall:
        'The app is replaced only after SHA-512 and signature checks; the previous app and user data are backed up first and restored automatically if startup verification fails.',
      resultInstallDetail:
        'The official release passed verification and startup checks. The previous app and data backup are retained for rollback.',
      journalTitle: 'The database has an unfinished journal',
      journalDesc:
        'These leftover files leave the database in an unfinished state. After you confirm, Doctor copies the files byte-for-byte, lets SQLite roll back the journal or replay the WAL, and checks integrity.',
      journalFiles: 'Leftover database files',
      journalKindJournal: 'Rollback journal',
      journalKindWal: 'WAL',
      journalKindShm: 'WAL index',
      journalProgress: 'Recovering the database journal',
      resultJournalDetail:
        'The database files were recovered and passed the integrity check, and Cherry Studio restarted and passed verification. The pre-repair files are archived byte-for-byte, so a rollback is available.',
      riskDescJournal:
        'The repair changes the database file state and may discard committed transactions that existed only in a damaged WAL. A byte-exact backup is taken first; confirm that you understand the risk.',
      riskScopeJournal:
        'Doctor only lets SQLite roll back the journal, replay or discard the WAL, and restores the original files automatically if verification fails. It never rebuilds the database.',
      permProgress: 'Clearing the read-only state on the database files',
      resultPermDetail:
        'The database files are writable again, and Cherry Studio restarted and passed verification. No file contents were changed.',
      riskDescPerm:
        'The repair adjusts the read and write permissions of the database files. Confirm that you understand the risk, then start.',
      riskScopePerm:
        'Doctor only clears the read-only state, records the original permissions for rollback, and does not modify the database contents.',
      resultBusyDetail:
        'The processes holding the database have stopped, and Cherry Studio restarted and passed verification. No database file was modified.',
      finishBusy: 'Done and close',
      riskDescBusy: 'The cleanup ends running Cherry Studio processes. Confirm that you understand the risk, then start.',
      riskScopeBusy:
        'Ending the processes closes Cherry Studio, and unsaved content may be lost. Doctor does not modify the database files.',
      backupTitle: 'Backup scope',
      backupDesc: 'Choose how much data to preserve. Starting the repair creates the backup first.',
      backupDest: 'Backup location',
      backupSize: 'Backup size',
      backupTime: 'Created',
      backedUp: 'Backed up',
      backupWillCreate: 'The backup is created here as soon as the repair starts:',
      modeFull: 'Full backup',
      modeFullDesc: 'Data, runtime, recent logs, and boot configuration',
      modeDb: 'Standard backup',
      modeDbDesc: 'Database, boot configuration, and recent logs',
      modeMinimal: 'Database only',
      modeMinimalDesc: 'A database snapshot with fewer recovery options',
      riskTitle: 'Risk confirmation',
      riskDesc: 'The repair writes to the database. Confirm that you understand the risk, then start the repair.',
      riskScope:
        'The repair writes to the database. If verification fails, Doctor rolls back to the backup above automatically.',
      riskDescFixed: 'The repair rewrites the migration ledger or cancels interrupted jobs. Confirm that you understand the risk, then start the repair.',
      riskScopeFixed: 'Doctor only changes the migration ledger or job rows; a backup is created first and the original data is restored automatically if verification fails.',
      generalOptIn:
        'Enable the general fallback if standard repair fails (runs shell in an isolated copy of your user data with your current user permissions)',
      riskDescGeneral:
        'With the general fallback enabled, if standard repair fails it runs shell commands and edits files in a copy of your user data. Commands run with your current user permissions and are not an OS-level sandbox. Confirm that you understand the risk, then start the repair.',
      riskScopeGeneral:
        'Only changes inside the working copy are applied after database validation, with a rollback snapshot recorded first; startup verification failure restores it automatically. Commands run directly outside the copy are neither applied nor rolled back.',
      startRepair: 'Confirm and start repair',
      prevStep: 'Back',
      nextStep: 'Next',
      progressTitle: 'Repair in progress',
      progressDesc:
        'Doctor validates every change and restores the backup automatically if anything fails. You can cancel at any time.',
      progressStage: 'Step {index}/{total}',
      progressElapsed: 'Elapsed {time}',
      progressWaiting: 'Waiting for Cherry Studio to exit',
      progressDiagnosing: 'Diagnosing the data',
      progressValidating: 'Validating the model',
      progressBackingUp: 'Creating the data backup',
      progressRepairing: 'The repair assistant is analyzing and working on the data',
      progressVerifying: 'Verifying that Cherry Studio starts',
      techLog: 'Technical log',
      cancelRepair: 'Cancel repair',
      cancelConfirm: 'Stop the repair? If a change was already written, Doctor rolls back to the backup first.',
      activityEmpty: 'Waiting to start…',
      resultOk: 'Repair succeeded',
      resultOkDetail:
        'Cherry Studio restarted and passed verification. The fix is in the database, and the app is ready to use.',
      resultGeneralDetail:
        'The general fallback fix was applied and passed startup verification. The pre-apply snapshot and backup are retained for rollback.',
      resultRecoveryDetail:
        'The previous database is back in place and Cherry Studio restarted and passed verification. The unfinished restore record is disabled, and the original backup archive is untouched.',
      resultBad: 'Repair did not finish',
      resultBadDetail:
        'Nothing was written, so your data is unchanged. Download the report and try again later.',
      resultRolled: 'Rolled back',
      resultRolledDetail:
        'Verification failed and the database was restored from the pre-repair backup. Your data is intact.',
      resultManualRolledDetail: 'Rolled back to the pre-repair backup as you asked. Your data is intact.',
      resultRollbackFailed: 'Rollback did not finish',
      resultRollbackFailedDetail:
        'Automatic rollback failed, so the current data may still contain a partial change. Download the report and open the data folder; do not keep using Cherry Studio until you confirm the data is restored.',
      resultCancelled: 'Repair cancelled',
      resultCancelledDetail: 'Stopped as you asked; nothing was written to the database.',
      uploadTitle: 'Send diagnostics',
      uploadDesc:
        'The repair did not succeed. You can send Doctor’s redacted diagnostics to the Cherry Studio team to help us find the cause. Nothing is sent until you tick the box and click upload.',
      uploadIncludes:
        'Includes: the repair report, findings, Doctor runtime details (version, platform, locale), repair steps and outcome, and the backup SHA-256. The report may contain local paths and error text; keys and tokens are removed, and your home directory is replaced with ~.',
      uploadExcludes: 'Does not include: database contents, chat records, raw application logs, or account tokens.',
      uploadConsent: 'I have read and agree to send the diagnostics above',
      uploadButton: 'Upload diagnostics',
      uploadRetry: 'Retry upload',
      uploading: 'Uploading…',
      uploadDone: 'Uploaded. Report ID: {{id}}',
      uploadView: 'View report',
      uploadLocalHint: 'You can always download the local report instead; nothing is sent unless you upload.',
      reason: 'Reason',
      conclusion: 'Conclusion',
      summary: 'Model summary',
      details: 'Technical details',
      moreModels: 'More provider models ({count})',
      activityWork: 'Working',
      activityFailed: 'did not complete',
      modelOk: 'Model available',
      modelBad: 'Model unavailable',
      activityError: 'The repair ran into a problem',
      modelReasons: {
        auth: 'API key rejected or the model is not permitted',
        timeout: 'Connection timed out',
        empty: 'The model returned an empty reply',
        missing: 'The provider does not offer this model',
        tool: 'The model cannot call tools',
        generic: 'Failed the availability check'
      },
      activityTitle: 'Diagnosis and model check',
      activityDesc: 'Diagnosis only reads data, and model checks do not modify any files.',
      activitySteps: {
        list_files: 'Checked the data directory',
        read_file: 'Read the configuration files',
        search_logs: 'Analyzed the startup logs',
        sqlite_read: 'Inspected the database contents',
        sqlite_exec: 'Corrected the database records',
        write_sandbox_file: 'Prepared the repair script',
        write_workspace_file: 'Edited a workspace file',
        delete_workspace_file: 'Removed a workspace file',
        run_shell: 'Ran a shell command',
        commit_fix: 'Applied the fix',
        finish: 'Wrapped up the repair'
      },
      report: 'Download report',
      openBackup: 'Open backup folder',
      openData: 'Open data folder',
      launchApp: 'Open Cherry Studio',
      finish: 'Keep backup and close',
      launchFailed: 'Could not start Cherry Studio',
      rollback: 'Roll back to backup',
      rollbackConfirm:
        'Overwrite the current database with the pre-repair backup and quarantine the current files. Continue?',
      cleanup: 'Clean up files',
      cleanupConfirm: 'Remove the sandbox and temporary files? The backup is kept.',
      cleanupDone: 'Cleanup complete',
      database: 'Database',
      backupArchive: 'Backup archive',
      sha: 'SHA-256',
      modelUsed: 'Model',
      phase: 'Phase',
      requestFailed: 'Request failed',
      authFailed: 'Invalid access token. Reopen the page from the URL printed when Doctor started.',
      closedTitle: 'Doctor service stopped',
      closedDesc: 'This page is no longer live and can be closed.',
      issueCategories: {
        'database-missing': 'Database is missing',
        'database-empty': 'Database is empty',
        'wal-orphan': 'Orphaned WAL journal',
        'database-corrupt': 'Database integrity check failed',
        'database-integrity': 'Database integrity check passed',
        migrations: 'Migration records',
        'migration-drift': 'Migration table is missing',
        'database-unopenable': 'Database cannot be opened',
        'restore-journal': 'Unfinished restore journal',
        'restore-stranded': 'Interrupted restore',
        'database-busy': 'Database held by another process',
        'database-readonly': 'Database files are read-only',
        'database-journal': 'Database journal is unfinished',
        'logs-fatal': 'Fatal error in logs',
        'data-unwritable': 'Data directory is not writable',
        'disk-space': 'Low disk space',
        'backup-metadata': 'Invalid backup metadata',
        'backup-version': 'Unsupported backup format',
        'backup-resource': 'Incomplete backup resources',
        'backup-database': 'Backup database unavailable',
        'backup-integrity': 'Backup database integrity',
        'backup-migrations': 'Backup migration records',
        'backup-chain': 'Backup migration chain',
        'backup-schema': 'Backup schema check',
        'backup-platform': 'Cross-platform restore',
        'backup-age': 'Backup age',
        'backup-journal': 'Restore journal in backup',
        'backup-sidecar': 'Database sidecars in backup',
        'backup-paths': 'Unsafe paths in backup',
        'restore-complete': 'Backup restored',
        'migration-ledger': 'Migration ledger mismatch',
        'job-interrupted': 'Interrupted jobs',
        'app-install': 'App installation needs repair',
        'startup-ok': 'Startup check passed',
        'no-issues': 'No obvious problems'
      },
      phases: {
        init: 'Waiting to start',
        waiting: 'Waiting for Cherry Studio to exit',
        diagnosing: 'Diagnosing',
        validating: 'Validating models',
        ready: 'Ready to repair',
        'backing-up': 'Creating backup',
        repairing: 'Repairing',
        verifying: 'Verifying startup',
        succeeded: 'Repair succeeded',
        failed: 'Repair failed',
        'rolled-back': 'Rolled back'
      }
    }
  }

  const ICONS = {
    check:
      '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6L9 17l-5-5"/></svg>',
    alert:
      '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 9v4"/><path d="M10.3 3.9L1.8 18a2 2 0 001.7 3h17a2 2 0 001.7-3L13.7 3.9a2 2 0 00-3.4 0z"/><path d="M12 17h.01"/></svg>',
    info: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><path d="M12 11v5"/><path d="M12 8h.01"/></svg>',
    tool: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14.7 6.3a4 4 0 105.4 5.4l-9 9A2.8 2.8 0 117 16.7l9-9z"/></svg>',
    spark:
      '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8L12 3z"/><path d="M19 15l.9 2.1L22 18l-2.1.9L19 21l-.9-2.1L16 18l2.1-.9L19 15z"/></svg>',
    cpu: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="6" width="12" height="12" rx="2"/><path d="M9 1v3M15 1v3M9 20v3M15 20v3M1 9h3M1 15h3M20 9h3M20 15h3"/></svg>',
    archive:
      '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="4" rx="1"/><path d="M5 8v11a1 1 0 001 1h12a1 1 0 001-1V8M10 12h4"/></svg>',
    x: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6L6 18M6 6l12 12"/></svg>',
    flag: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 21V4"/><path d="M5 4h11l-1.5 4L16 12H5"/></svg>',
    dot: '<svg viewBox="0 0 24 24" fill="currentColor"><circle cx="12" cy="12" r="3"/></svg>'
  }

  const params = new URLSearchParams((location.hash || '').replace(/^#/, ''))
  const hashToken = params.get('token')
  if (hashToken) {
    sessionStorage.setItem('doctor.token', hashToken)
    history.replaceState(null, '', location.pathname + location.search)
  }
  const token = hashToken || sessionStorage.getItem('doctor.token') || ''
  const storedLocale = localStorage.getItem('doctor.locale')
  let locale =
    storedLocale === 'zh' || storedLocale === 'en'
      ? storedLocale
      : (navigator.language || '').toLowerCase().startsWith('zh')
        ? 'zh'
        : 'en'
  let state = null
  let localSelected = ''
  let busyAction = ''
  let streamAbort = null
  let toastTimer = null
  let viewStep = null
  let lastPhase = ''
  let shuttingDown = false
  let backupBusy = false
  let uploadConsent = false
  let generalFallback = false
  let manualDraft = { provider: '', model: '', baseUrl: '', apiKey: '' }
  let manualOpen = null

  const el = (id) => document.getElementById(id)
  const t = (key) => (I18N[locale] && I18N[locale][key]) || I18N.en[key] || key

  function findingSummary(finding) {
    return locale === 'zh' && finding.summaryZh ? finding.summaryZh : finding.summary
  }

  function plainText(value) {
    return String(value ?? '')
      .replace(/\*\*(.+?)\*\*/g, '$1')
      .replace(/`([^`]+)`/g, '$1')
  }

  function esc(value) {
    return String(value ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;')
  }

  function toast(message) {
    const node = el('toast')
    node.textContent = message
    node.classList.add('show')
    clearTimeout(toastTimer)
    toastTimer = setTimeout(() => node.classList.remove('show'), 4200)
  }

  async function api(path, options = {}) {
    const response = await fetch(path, {
      ...options,
      headers: {
        'Content-Type': 'application/json',
        Authorization: `Bearer ${token}`,
        ...options.headers
      }
    })
    if (response.status === 401) {
      toast(t('authFailed'))
      throw new Error(t('authFailed'))
    }
    const text = await response.text()
    let payload = null
    try {
      payload = text ? JSON.parse(text) : null
    } catch {
      payload = null
    }
    if (!response.ok) {
      throw new Error((payload && payload.error) || text || t('requestFailed'))
    }
    return payload
  }

  function setConnection(status) {
    const node = el('conn')
    node.classList.remove('online', 'offline')
    if (status === 'online') node.classList.add('online')
    if (status === 'offline') node.classList.add('offline')
    node.querySelector('span:last-child').textContent =
      status === 'online' ? t('connected') : status === 'offline' ? t('disconnected') : t('connecting')
  }

  function applyLocale() {
    document.documentElement.lang = locale === 'zh' ? 'zh-CN' : 'en'
    document.querySelectorAll('[data-i18n]').forEach((node) => {
      node.textContent = t(node.dataset.i18n)
    })
    document.querySelectorAll('[data-i18n-placeholder]').forEach((node) => {
      node.setAttribute('placeholder', t(node.dataset.i18nPlaceholder))
    })
    document.querySelectorAll('[data-locale]').forEach((node) => {
      node.classList.toggle('active', node.dataset.locale === locale)
    })
    el('quitButton').textContent = t('quit')
    el('menuButton').setAttribute('aria-label', t('menu'))
    el('menuButton').setAttribute('title', t('menu'))
    const noticeClose = el('noticeClose')
    if (noticeClose) noticeClose.setAttribute('aria-label', t('noticeClose'))
    const backupClose = el('backupClose')
    if (backupClose) backupClose.setAttribute('aria-label', t('backupClose'))
    fillNotice()
  }

  function restorePhrase() {
    return locale === 'zh' ? '恢复' : 'RESTORE'
  }

  function phaseOf(snapshot) {
    return snapshot?.phase || 'init'
  }

  function stepForPhase(phase) {
    switch (phase) {
      case 'init':
      case 'waiting':
      case 'diagnosing':
      case 'validating':
      case 'ready':
      case 'healthy':
        // Model checks run with the diagnosis; the user advances on request.
        return 'diagnose'
      case 'backing-up':
      case 'repairing':
        return 'repair'
      case 'verifying':
      case 'succeeded':
      case 'failed':
      case 'rolled-back':
        return 'verify'
      default:
        return 'diagnose'
    }
  }

  function activeView() {
    return viewStep || stepForPhase(phaseOf(state))
  }

  function isBusy(snapshot) {
    return ['waiting', 'diagnosing', 'validating', 'backing-up', 'repairing', 'verifying'].includes(phaseOf(snapshot))
  }

  function selectedLabel(snapshot) {
    if (!snapshot) return ''
    if (localSelected) return localSelected
    if (snapshot.selected) return snapshot.selected
    if (snapshot.recommended) return snapshot.recommended
    const first = (snapshot.candidates || []).find((candidate) => candidate.status === 'ok')
    return first ? first.label : ''
  }

  function canStartRepair() {
    return (
      Boolean(state && state.recovery) ||
      Boolean(state && state.busy && !state.busy.blocked) ||
      Boolean(state && state.permissions && !state.permissions.blocked) ||
      Boolean(state && state.journal) ||
      Boolean(state && state.modelFree && !(state.install && state.install.error)) ||
      Boolean(selectedLabel(state))
    )
  }

  function generalFallbackEligible() {
    return Boolean(
      state &&
        !state.recovery &&
        !state.busy &&
        !state.permissions &&
        !state.journal &&
        !state.install &&
        !state.modelFree &&
        selectedLabel(state)
    )
  }

  function render() {
    if (!state || shuttingDown) return
    const phase = phaseOf(state)
    if (phase !== lastPhase) {
      viewStep = null
      lastPhase = phase
      if (!['failed', 'rolled-back'].includes(phase)) uploadConsent = false
    }
    const manualFocus = document.activeElement?.dataset?.manualField || ''
    renderSteps()
    const content = el('content')
    const view = activeView()
    const blocks = []

    switch (view) {
      case 'diagnose':
        blocks.push(
          phase === 'healthy'
            ? healthyCard()
            : phase === 'init'
              ? hero()
              : state.findings?.length
                ? findingsCard()
                : activityCard()
        )
        break
      case 'model':
        blocks.push(
          state.install
            ? installModelCard()
            : state.modelFree
              ? modelFreeCard()
              : state.recovery
                ? recoveryModelCard()
                : state.busy
                  ? busyModelCard()
                  : state.permissions
                    ? permModelCard()
                    : state.journal
                      ? journalModelCard()
                      : state.candidates?.length
                        ? modelCard()
                        : ['ready', 'failed', 'rolled-back'].includes(phase)
                          ? noModelCard()
                          : activityCard()
        )
        break
      case 'confirm':
        if (state.recovery && !state.backup && ['ready', 'failed', 'rolled-back'].includes(phase)) {
          blocks.push(recoveryCard())
          blocks.push(riskCard())
        } else if (state.busy && !state.backup && ['ready', 'failed', 'rolled-back'].includes(phase)) {
          blocks.push(busyCard())
          if (!state.busy.blocked) blocks.push(riskCard())
        } else if (state.permissions && !state.backup && ['ready', 'failed', 'rolled-back'].includes(phase)) {
          blocks.push(permCard())
          if (!state.permissions.blocked) blocks.push(riskCard())
        } else if (state.journal && !state.backup && ['ready', 'failed', 'rolled-back'].includes(phase)) {
          blocks.push(journalCard())
          blocks.push(riskCard())
        } else if (state.install && !state.backup && ['ready', 'failed', 'rolled-back'].includes(phase)) {
          blocks.push(installCard())
          if (!state.install.error) blocks.push(riskCard())
        } else if (state.modelFree && !state.backup && ['ready', 'failed', 'rolled-back'].includes(phase)) {
          blocks.push(modelFreeCard())
          blocks.push(riskCard())
        } else if (!selectedLabel(state) && ['ready', 'failed', 'rolled-back'].includes(phase) && !state.backup) {
          blocks.push(noModelCard())
        } else if (!state.backup && ['ready', 'failed', 'rolled-back'].includes(phase)) {
          blocks.push(backupCard())
          blocks.push(riskCard())
        } else {
          blocks.push(activityCard())
        }
        break
      case 'repair':
        blocks.push(activityCard())
        break
      case 'verify':
        blocks.push(
          ['succeeded', 'failed', 'rolled-back'].includes(phase) &&
          (state.backup || state.failureKind || state.busy || state.permissions || state.journal || state.recovery)
            ? resultCard()
            : activityCard()
        )
        if (['failed', 'rolled-back'].includes(phase) && state.failureKind !== 'cancelled' && state.upload?.available) {
          blocks.push(uploadCard())
        }
        break
    }

    if (!isBusy(state) && reachedSteps().length > 1) {
      const startHere = view === 'confirm' && confirmStartable() && canStartRepair()
      const next = stepNeighbor(1)
      const action = startHere
        ? `<button class="button" id="startButton" ${canStartRepair() && busyAction !== 'start' ? '' : 'disabled'}>
            ${busyAction === 'start' ? '<span class="spinner"></span>' : ''}${esc(t('startRepair'))}
          </button>`
        : next
          ? `<button class="button secondary" id="nextStep">${esc(t('nextStep'))}</button>`
          : `<button class="button secondary quit-service">${esc(t('quit'))}</button>`
      blocks.push(`<div class="step-nav">
        <button class="button secondary" id="prevStep" ${stepNeighbor(-1) ? '' : 'disabled'}>${esc(t('prevStep'))}</button>
        ${action}
      </div>`)
    }

    content.innerHTML = blocks.join('')
    bind()
    restoreManualForm(manualFocus)
    applyLocale()
  }

  function launchNote() {
    return state.launchReason
      ? `<div class="hero-note">${ICONS.info}<span>${esc(t('launchReason'))} ${esc(state.launchReason)}</span></div>`
      : ''
  }

  function fillNotice() {
    const list = el('noticeList')
    if (!list) return
    const items = t('noticeItems')
    list.innerHTML = (Array.isArray(items) ? items : [])
      .map((item) => `<li><strong>${esc(item.title)}</strong><span>${esc(item.text)}</span></li>`)
      .join('')
  }

  function hero() {
    const restored = (state.findings || []).find((finding) => finding.category === 'restore-complete')
    const restoredNote = restored
      ? `<p class="hero-status"><span class="status-dot"></span><span>${esc(restored.summary)}</span></p>
        ${restored.evidence ? `<p class="hint">${esc(t('backupRestoreArchive'))}: ${esc(restored.evidence)}</p>` : ''}`
      : ''
    return `<section class="card hero">
      <div class="hero-icon"><img src="/logo.png" alt="" /></div>
      <h1>${esc(t('startTitle'))}</h1>
      <p>${esc(t('startBody'))}${esc(t('noticeConsentBefore'))}<button type="button" class="notice-link" id="noticeLink">${esc(t('noticeLink'))}</button>${esc(t('noticeConsentAfter'))}</p>
      ${restoredNote}
      ${launchNote()}
      <div class="actions">
        <button class="button" id="prepareButton" ${busyAction === 'prepare' ? 'disabled' : ''}>
          ${busyAction === 'prepare' ? '<span class="spinner"></span>' : ''}
          ${esc(t('start'))}
        </button>
      </div>
    </section>`
  }

  function healthyCard() {
    const detail = state.startupDetail
      ? `<p class="hero-status"><span class="status-dot"></span><span>${esc(state.startupDetail)}</span></p>`
      : ''
    return `<section class="card hero">
      <div class="hero-icon success">${ICONS.check}</div>
      <h1>${esc(t('healthyTitle'))}</h1>
      <p>${esc(t('healthyDesc'))}</p>
      ${detail}
      <div class="actions">
        <button class="button quit-service">${esc(t('quit'))}</button>
        <button class="button secondary" id="continueButton" ${busyAction === 'prepare' ? 'disabled' : ''}>
          ${busyAction === 'prepare' ? '<span class="spinner"></span>' : ''}
          ${esc(t('healthyContinue'))}
        </button>
      </div>
    </section>`
  }

  function visibleSteps(snapshot) {
    return snapshot.steps || []
  }

  function reachedSteps() {
    return visibleSteps(state).filter((step) => step.status !== 'pending')
  }

  function stepNeighbor(direction) {
    const reached = reachedSteps()
    const index = reached.findIndex((step) => step.id === activeView())
    if (index < 0) return ''
    const target = reached[index + direction]
    return target ? target.id : ''
  }

  function renderSteps() {
    const steps = visibleSteps(state)
    const labels = t('steps')
    const view = activeView()
    const viewIndex = steps.findIndex((step) => step.id === view)
    const navigable = !isBusy(state)
    const failedPhase = phaseOf(state) === 'failed'
    el('steps').innerHTML = steps
      .map((step, index) => {
        // Rail follows the viewed step, so later steps stay unstarted until
        // the user advances past the earlier results.
        let status = viewIndex >= 0 && index > viewIndex ? 'pending' : step.status || 'pending'
        if (failedPhase && status === 'active') status = 'failed'
        const canOpen = navigable && (step.status || 'pending') !== 'pending'
        return `<li class="step ${status} ${canOpen ? 'nav' : ''} ${view === step.id ? 'viewing' : ''}" data-step="${esc(step.id)}">
          <span class="step-dot">${status === 'done' ? ICONS.check : status === 'failed' ? ICONS.x : index + 1}</span>
          <span class="step-label">${esc(labels[step.id] || step.id)}</span>
        </li>`
      })
      .join('')
  }

  function findingTitle(finding) {
    const categories = t('issueCategories') || {}
    return categories[finding.category] || finding.category
  }

  function findingItem(finding) {
    const icon = finding.severity === 'error' ? ICONS.x : finding.severity === 'warning' ? ICONS.alert : ICONS.info
    return `<div class="finding ${esc(finding.severity)}">
      <span class="finding-icon">${icon}</span>
      <div class="finding-body">
        <div class="finding-title">${esc(findingTitle(finding))}</div>
        <div class="finding-detail">${esc(findingSummary(finding))}${finding.evidence ? ` · ${esc(finding.evidence)}` : ''}</div>
      </div>
    </div>`
  }

  function findingsCard() {
    const all = state.findings || []
    const problems = all.filter((finding) => finding.severity !== 'info')
    const passed = all.filter((finding) => finding.severity === 'info')
    const passedBlock = passed.length
      ? `<details class="result-more"><summary>${esc(t('findingsPassed').replace('{count}', String(passed.length)))}</summary>
          <div class="findings">${passed.map(findingItem).join('')}</div>
        </details>`
      : ''
    const busy = isBusy(state)
    const latest = (state.activity || []).at(-1)
    const progress =
      busy && latest?.summary
        ? `<div class="progress-line" role="status"><span class="spinner"></span><span>${esc(latest.summary)}</span></div>`
        : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('findingsTitle'))}</h2><p class="card-desc">${esc(t('findingsDesc'))}</p></div>
        <span class="badge ${all.some((f) => f.severity === 'error') ? 'fail' : 'ok'}">${esc(t('phases')[phaseOf(state)] || '')}</span>
      </div>
      ${progress}
      ${launchNote()}
      ${problems.length ? `<div class="section-label">${esc(t('findingsProblems'))}</div>` : ''}
      <div class="findings">${problems.map(findingItem).join('') || `<div class="empty">${esc(t('noFindings'))}</div>`}</div>
      ${passedBlock}
    </section>`
  }

  function modelRow(candidate, selected) {
    const badges = []
    if (candidate.recommended) badges.push(`<span class="badge recommend">${esc(t('recommend'))}</span>`)
    if (candidate.status === 'ok') badges.push(`<span class="badge ok">${esc(t('validated'))}</span>`)
    if (candidate.status === 'failed') badges.push(`<span class="badge fail">${esc(t('failed'))}</span>`)
    if (candidate.status === 'unvalidated') badges.push(`<span class="badge">${esc(t('unvalidated'))}</span>`)
    const meta = [candidate.providerName || candidate.providerId]
    if (candidate.contextWindow) meta.push(`${t('context')} ${Math.round(candidate.contextWindow / 1000)}k`)
    if (typeof candidate.pricePerMillion === 'number')
      meta.push(`${t('price')} ${candidate.pricePerMillion.toFixed(2)}/M`)
    if (candidate.status === 'failed' && candidate.reason) meta.push(friendlyModelReason(candidate.reason))
    const checked = candidate.label === selected ? 'checked' : ''
    const testing = busyAction === `test:${candidate.label}`
    return `<label class="model-row ${checked ? 'selected' : ''}">
      <input type="radio" name="model" value="${esc(candidate.label)}" ${checked} />
      <div class="model-main">
        <div class="model-name">${esc(candidate.displayName)} <span class="badge">${esc(candidate.modelId)}</span>${badges.join('')}</div>
        <div class="model-meta">${esc(meta.join(' · '))}</div>
      </div>
      <button type="button" class="button ghost small test-model" data-label="${esc(candidate.label)}" ${testing ? 'disabled' : ''}>
        ${testing ? '<span class="spinner"></span>' : ''}${esc(testing ? t('testing') : t('test'))}
      </button>
    </label>`
  }

  function friendlyModelReason(reason) {
    const value = (reason || '').toLowerCase()
    const reasons = t('modelReasons')
    if (/(401|403|unauthor|forbidden|invalid key|invalid api)/.test(value)) return reasons.auth
    if (/(timeout|timed out|deadline)/.test(value)) return reasons.timeout
    if (/(empty reply|empty response|empty content|no content)/.test(value)) return reasons.empty
    if (/(404|not found|not_found|model_not_found)/.test(value)) return reasons.missing
    if (/tool/.test(value)) return reasons.tool
    return reasons.generic
  }

  function isExtraCandidate(candidate, selected) {
    return (
      candidate.discovered &&
      !candidate.recommended &&
      candidate.status === 'unvalidated' &&
      candidate.label !== selected
    )
  }

  function hasUsableModel() {
    return (state.candidates || []).some((candidate) => candidate.status === 'ok' || candidate.recommended)
  }

  function manualDetailsOpen() {
    return manualOpen === null ? !hasUsableModel() : manualOpen
  }

  function manualFormMarkup() {
    const busy = busyAction === 'manual'
    return `<form id="manualModelForm" class="manual-form" autocomplete="off">
      <div class="manual-grid">
        <div class="field">
          <label for="manualProvider">${esc(t('manualProvider'))}</label>
          <input id="manualProvider" data-manual-field="provider" type="text" spellcheck="false" placeholder="${esc(t('manualProviderPlaceholder'))}" />
        </div>
        <div class="field">
          <label for="manualModel">${esc(t('manualModel'))}</label>
          <input id="manualModel" data-manual-field="model" type="text" spellcheck="false" placeholder="${esc(t('manualModelPlaceholder'))}" />
        </div>
        <div class="field">
          <label for="manualBaseUrl">${esc(t('manualBaseUrl'))}</label>
          <input id="manualBaseUrl" data-manual-field="baseUrl" type="text" spellcheck="false" placeholder="${esc(t('manualBaseUrlPlaceholder'))}" />
        </div>
        <div class="field">
          <label for="manualApiKey">${esc(t('manualApiKey'))}</label>
          <input id="manualApiKey" data-manual-field="apiKey" type="password" spellcheck="false" autocomplete="new-password" placeholder="${esc(t('manualApiKeyPlaceholder'))}" />
        </div>
      </div>
      <p class="hint">${esc(t('manualDesc'))}</p>
      <div class="inline-actions">
        <button type="submit" class="button small" id="manualModelSubmit" ${busy ? 'disabled' : ''}>
          ${busy ? '<span class="spinner"></span>' : ''}${esc(busy ? t('manualTesting') : t('manualSubmit'))}
        </button>
      </div>
    </form>`
  }

  function restoreManualForm(focusField) {
    document.querySelectorAll('[data-manual-field]').forEach((input) => {
      input.value = manualDraft[input.dataset.manualField] || ''
    })
    if (focusField) {
      const target = document.querySelector(`[data-manual-field="${focusField}"]`)
      if (target) target.focus()
    }
  }

  function modelCard() {
    const selected = selectedLabel(state)
    const primary = state.candidates.filter((candidate) => !isExtraCandidate(candidate, selected))
    const extra = state.candidates.filter((candidate) => isExtraCandidate(candidate, selected))
    const rows = primary.map((candidate) => modelRow(candidate, selected)).join('')
    const extraRows = extra.map((candidate) => modelRow(candidate, selected)).join('')
    const more = extra.length
      ? `<details class="model-more"><summary>${esc(t('moreModels').replace('{count}', String(extra.length)))}</summary><div class="model-list">${extraRows}</div></details>`
      : ''
    const manualOpenState = manualDetailsOpen()
    const manual =
      phaseOf(state) === 'ready'
        ? `<details class="model-manual" ${manualOpenState ? 'open' : ''} data-render-open="${manualOpenState}"><summary>${esc(t('manualTitle'))}</summary>${manualFormMarkup()}</details>`
        : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('modelTitle'))}</h2><p class="card-desc">${esc(t('modelDesc'))}</p></div>
      </div>
      <div class="model-list">${rows || `<div class="empty">${esc(t('noCandidates'))}</div>`}</div>
      ${more}
      ${manual}
    </section>`
  }

  function noModelCard() {
    const manual = phaseOf(state) === 'ready' ? manualFormMarkup() : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('noModelTitle'))}</h2><p class="card-desc">${esc(t('noModelDesc'))}</p></div>
      </div>
      ${manual}
      <div class="inline-actions">
        <button class="button secondary small" data-reveal="data">${esc(t('openData'))}</button>
        <button class="button ghost small" id="retryDiagnosis" ${busyAction === 'prepare' ? 'disabled' : ''}>
          ${busyAction === 'prepare' ? '<span class="spinner"></span>' : ''}${esc(t('retryDiagnosis'))}
        </button>
      </div>
    </section>`
  }

  function recoveryModelCard() {
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('recoveryModelTitle'))}</h2><p class="card-desc">${esc(t('recoveryModelDesc'))}</p></div>
      </div>
    </section>`
  }

  function recoveryCard() {
    const recovery = state.recovery || {}
    const rows = []
    if (recovery.aside) rows.push([t('recoveryAside'), recovery.aside])
    if (recovery.journalState) rows.push([t('recoveryJournal'), recovery.journalState])
    const destination = state.sessionDir
      ? `<p class="hint">${esc(t('recoveryBackupHint'))} <span class="mono">${esc(state.sessionDir)}/backup</span></p>`
      : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('recoveryTitle'))}</h2><p class="card-desc">${esc(t('recoveryDesc'))}</p></div>
      </div>
      <dl class="kv">${rows
        .map(([label, value]) => `<dt>${esc(label)}</dt><dd class="mono">${esc(value)}</dd>`)
        .join('')}</dl>
      ${destination}
    </section>`
  }

  function busyModelCard() {
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('busyModelTitle'))}</h2><p class="card-desc">${esc(t('busyModelDesc'))}</p></div>
      </div>
    </section>`
  }

  function busyProcessRows(entries) {
    return entries
      .map((entry) => {
        const name = entry.name || 'Cherry Studio'
        const path = entry.path ? `<span class="mono">${esc(entry.path)}</span>` : ''
        return `<dt>${esc(name)} · PID ${esc(String(entry.pid))}</dt><dd>${path}</dd>`
      })
      .join('')
  }

  function busyCard() {
    const busy = state.busy || {}
    const holders = busy.holders || []
    const residual = busy.residual || []
    const partial = Boolean(busy.partial)
    const foreign = holders.filter((entry) => !entry.cherry)
    const blocked = Boolean(busy.blocked)
    const holdersTitle = blocked ? t('busyBlockedDesc') : partial ? t('busyPartial') : t('busyDesc')
    // Holders are the only cleanup targets where the platform can attribute
    // open files; elsewhere the residual Cherry processes stand in for them.
    // Foreign holders are repeated in the warning block below.
    const listed = blocked ? holders.filter((entry) => entry.cherry) : partial ? residual : holders
    const holderRows = busyProcessRows(listed)
    const foreignBlock = blocked
      ? `<div class="risk-warning">${ICONS.alert}<span>${esc(t('busyForeign'))}</span></div>
         <dl class="kv">${busyProcessRows(foreign)}</dl>
         <div class="inline-actions">
           <button class="button ghost small" id="retryDiagnosis" ${busyAction === 'prepare' ? 'disabled' : ''}>
             ${busyAction === 'prepare' ? '<span class="spinner"></span>' : ''}${esc(t('retryDiagnosis'))}
           </button>
         </div>`
      : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('busyTitle'))}</h2><p class="card-desc">${esc(holdersTitle)}</p></div>
      </div>
      ${holderRows ? `<p class="hint">${esc(t('busyHolders'))}</p><dl class="kv">${holderRows}</dl>` : ''}
      ${foreignBlock}
    </section>`
  }

  function permModelCard() {
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('permModelTitle'))}</h2><p class="card-desc">${esc(t('permModelDesc'))}</p></div>
      </div>
    </section>`
  }

  function journalModelCard() {
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('journalModelTitle'))}</h2><p class="card-desc">${esc(t('journalModelDesc'))}</p></div>
      </div>
    </section>`
  }

  function installModelCard() {
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('installModelTitle'))}</h2><p class="card-desc">${esc(t('installModelDesc'))}</p></div>
      </div>
    </section>`
  }

  function installCard() {
    const install = state.install || {}
    const rows = []
    if (install.target) rows.push([t('installTarget'), install.target])
    if (install.currentVersion) rows.push([t('installCurrent'), install.currentVersion])
    if (install.version) rows.push([t('installVersion'), install.version])
    if (install.feed && !install.error) rows.push([t('installFeed'), install.feed])
    if (install.backupPath) rows.push([t('installBackup'), install.backupPath])
    const errorBlock = install.error
      ? `<div class="risk-warning">${ICONS.alert}<span>${esc(t('installUnavailable'))}: ${esc(install.error)}</span></div>
         <div class="inline-actions">
           <button class="button ghost small" id="retryDiagnosis" ${busyAction === 'prepare' ? 'disabled' : ''}>
             ${busyAction === 'prepare' ? '<span class="spinner"></span>' : ''}${esc(t('retryDiagnosis'))}
           </button>
         </div>`
      : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('installTitle'))}</h2><p class="card-desc">${esc(t('installDesc'))}</p></div>
      </div>
      ${rows.length ? `<dl class="kv">${rows.map(([label, value]) => `<dt>${esc(label)}</dt><dd class="mono">${esc(value)}</dd>`).join('')}</dl>` : ''}
      ${errorBlock}
    </section>`
  }

  function modelFreeCard() {
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('fixedModelTitle'))}</h2><p class="card-desc">${esc(t('fixedModelDesc'))}</p></div>
      </div>
    </section>`
  }

  function journalCard() {
    const journal = state.journal || {}
    const files = journal.files || []
    const rows = files
      .map((file) => {
        const kind =
          file.kind === 'journal'
            ? t('journalKindJournal')
            : file.kind === 'wal'
              ? t('journalKindWal')
              : t('journalKindShm')
        const meta = [kind, formatBytes(file.bytes)].filter(Boolean).join(' · ')
        return `<div class="file-row"><div class="file-path">${esc(file.path)}</div>${meta ? `<div class="file-meta">${esc(meta)}</div>` : ''}</div>`
      })
      .join('')
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('journalTitle'))}</h2><p class="card-desc">${esc(t('journalDesc'))}</p></div>
      </div>
      ${rows ? `<p class="hint">${esc(t('journalFiles'))}</p><div class="file-list">${rows}</div>` : ''}
    </section>`
  }

  function permCard() {
    const permissions = state.permissions || {}
    const files = permissions.files || []
    const blocked = Boolean(permissions.blocked)
    const rows = files
      .map((file) => {
        const flags = []
        if (file.readOnly) flags.push(t('permReadOnly'))
        if (file.immutable) flags.push(t('permImmutable'))
        if (file.owner && !file.owned) flags.push(`uid ${file.owner}`)
        const meta = [file.mode, flags.join(' / ')].filter(Boolean).join(' · ')
        return `<div class="file-row"><div class="file-path">${esc(file.path)}</div>${meta ? `<div class="file-meta">${esc(meta)}</div>` : ''}</div>`
      })
      .join('')
    const blockedBlock = blocked
      ? `<div class="risk-warning">${ICONS.alert}<span>${esc(t('permBlocked'))}</span></div>
         <div class="inline-actions">
           <button class="button ghost small" id="retryDiagnosis" ${busyAction === 'prepare' ? 'disabled' : ''}>
             ${busyAction === 'prepare' ? '<span class="spinner"></span>' : ''}${esc(t('retryDiagnosis'))}
           </button>
         </div>`
      : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('permTitle'))}</h2><p class="card-desc">${esc(blocked ? t('permBlockedDesc') : t('permDesc'))}</p></div>
      </div>
      ${rows ? `<p class="hint">${esc(t('permFiles'))}</p><div class="file-list">${rows}</div>` : ''}
      ${blockedBlock}
    </section>`
  }

  function backupCard() {
    const mode = state.backupMode || 'db'
    const modes = [
      ['full', t('modeFull'), t('modeFullDesc')],
      ['db', t('modeDb'), t('modeDbDesc')],
      ['minimal', t('modeMinimal'), t('modeMinimalDesc')]
    ]
      .map(
        ([id, title, desc]) => `<button type="button" class="mode ${mode === id ? 'active' : ''}" data-mode="${id}">
          <span class="mode-title"><span class="badge ${mode === id ? 'recommend' : ''}">${mode === id ? ICONS.check : ''}</span>${esc(title)}</span>
          <span class="mode-desc">${esc(desc)}</span>
        </button>`
      )
      .join('')
    const destination = state.sessionDir
      ? `<p class="hint">${esc(t('backupWillCreate'))} <span class="mono">${esc(state.sessionDir)}/backup</span></p>`
      : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('backupTitle'))}</h2><p class="card-desc">${esc(t('backupDesc'))}</p></div>
      </div>
      <div class="mode-grid">${modes}</div>
      ${destination}
    </section>`
  }

  function confirmStartable() {
    return !state.backup && ['ready', 'failed', 'rolled-back'].includes(phaseOf(state))
  }

  function riskCard() {
    const install = Boolean(state.install)
    const busy = Boolean(state.busy)
    const permissions = Boolean(state.permissions)
    const journal = Boolean(state.journal)
    const fixed = Boolean(state.modelFree) && !install && !busy && !permissions && !journal && !state.recovery
    const fallbackEligible = generalFallbackEligible()
    const general = fallbackEligible && generalFallback
    const desc = general
      ? t('riskDescGeneral')
      : install
        ? t('riskDescInstall')
        : busy
          ? t('riskDescBusy')
          : permissions
            ? t('riskDescPerm')
            : journal
              ? t('riskDescJournal')
              : fixed
                ? t('riskDescFixed')
                : t('riskDesc')
    const scope = general
      ? t('riskScopeGeneral')
      : install
        ? t('riskScopeInstall')
        : busy
          ? t('riskScopeBusy')
          : permissions
            ? t('riskScopePerm')
            : journal
              ? t('riskScopeJournal')
              : fixed
                ? t('riskScopeFixed')
                : t('riskScope')
    const optIn = fallbackEligible
      ? `<label class="upload-consent fallback-opt">
          <input type="checkbox" id="generalFallback" ${generalFallback ? 'checked' : ''} />
          <span>${esc(t('generalOptIn'))}</span>
        </label>`
      : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(t('riskTitle'))}</h2><p class="card-desc">${esc(desc)}</p></div>
      </div>
      <div class="risk">
        <div class="risk-warning">${ICONS.alert}<span>${esc(scope)}</span></div>
        ${optIn}
      </div>
    </section>`
  }

  function activityIcon(kind) {
    switch (kind) {
      case 'tool':
        return ICONS.tool
      case 'note':
        return ICONS.spark
      case 'model':
        return ICONS.cpu
      case 'backup':
        return ICONS.archive
      case 'finding':
        return ICONS.alert
      case 'error':
        return ICONS.x
      case 'result':
        return ICONS.flag
      case 'step':
        return ICONS.check
      default:
        return ICONS.dot
    }
  }

  function activityForView() {
    const items = state.activity || []
    const view = activeView()
    if (!['repair', 'verify'].includes(view)) return items.slice(-160)
    // Anchor at the latest repair attempt so the list does not jump from the
    // full diagnosis history to repair-only entries when the phase advances.
    const start = items.findLastIndex(
      (item) => item.kind === 'step' && /Using model|正在使用模型/.test(item.summary || '')
    )
    return items.slice(start > 0 ? start : 0).slice(-160)
  }

  function formatBytes(value) {
    if (!value) return ''
    const units = ['B', 'KB', 'MB', 'GB']
    let size = value
    let index = 0
    while (size >= 1024 && index < units.length - 1) {
      size /= 1024
      index += 1
    }
    const rounded = index === 0 || size >= 10 ? Math.round(size) : size.toFixed(1)
    return `${rounded} ${units[index]}`
  }

  function elapsedText() {
    if (!state.startedAt) return ''
    const seconds = Math.max(0, Math.floor((Date.now() - new Date(state.startedAt).getTime()) / 1000))
    const time = `${String(Math.floor(seconds / 60)).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}`
    return t('progressElapsed').replace('{time}', time)
  }

  function stageText() {
    const steps = state.steps || []
    const index = steps.findIndex((step) => step.status === 'active')
    if (index < 0) return ''
    return t('progressStage').replace('{index}', String(index + 1)).replace('{total}', String(steps.length))
  }

  function progressText(phase) {
    if (state.install && phase === 'repairing') return t('installProgress')
    if (state.recovery && phase === 'repairing') return t('recoveryProgress')
    if (state.busy && phase === 'repairing') return t('busyProgress')
    if (state.permissions && phase === 'repairing') return t('permProgress')
    if (state.journal && phase === 'repairing') return t('journalProgress')
    const key = {
      waiting: 'progressWaiting',
      diagnosing: 'progressDiagnosing',
      validating: 'progressValidating',
      'backing-up': 'progressBackingUp',
      repairing: 'progressRepairing',
      verifying: 'progressVerifying'
    }[phase]
    return key ? t(key) : ''
  }

  function activityCard() {
    const all = activityForView()
    // Only milestones reach the main list; SQL, tool calls, and model prose
    // would bury them for someone just waiting for their data back.
    const milestones = all.filter((item) => item.kind === 'step' || item.kind === 'error')
    const technical = all.filter((item) => item.kind !== 'step' && item.kind !== 'error')
    const items = milestones
      .map((item) => {
        const time = item.ts ? new Date(item.ts).toLocaleTimeString() : ''
        const failed = item.ok === false
        return `<div class="activity-item ${esc(item.kind)} ${failed ? 'error' : ''}">
          <span class="activity-icon">${activityIcon(item.kind)}</span>
          <div class="activity-text">${esc(item.summary)}</div>
          <span class="activity-time">${esc(time)}</span>
        </div>`
      })
      .join('')
    const technicalItems = technical
      .slice(-160)
      .map((item) => {
        const time = item.ts ? new Date(item.ts).toLocaleTimeString() : ''
        const raw = [item.name, item.summary].filter(Boolean).join(' · ')
        return `<div class="tech-item ${item.ok === false ? 'muted' : ''}">
          <span class="tech-time">${esc(time)}</span>
          <span class="tech-text" title="${esc(raw)}">${esc(raw)}</span>
        </div>`
      })
      .join('')
    const techBlock = technical.length
      ? `<details class="tech-log"><summary>${esc(t('techLog'))}</summary><div class="tech-items">${technicalItems}</div></details>`
      : ''
    const diagnosing = ['diagnose', 'model', 'confirm'].includes(activeView())
    const title = diagnosing ? t('activityTitle') : t('progressTitle')
    const desc = diagnosing ? t('activityDesc') : t('progressDesc')
    const phase = phaseOf(state)
    const cancelable = ['backing-up', 'repairing', 'verifying'].includes(phase)
    const busy = isBusy(state)
    const running = busy ? progressText(phase) : ''
    const progress = running
      ? `<div class="progress-line" role="status"><span class="spinner"></span><span>${esc(running)}</span>
            <span class="progress-meta">${esc(stageText())} <span data-elapsed>${esc(elapsedText())}</span></span></div>`
      : ''
    const backupChip = state.backup
      ? `<span class="badge ok" title="${esc(state.backup.path)}">${esc(t('backedUp'))}${
          state.backup.size ? ` · ${esc(formatBytes(state.backup.size))}` : ''
        }</span>`
      : ''
    return `<section class="card">
      <div class="card-head">
        <div><h2 class="card-title">${esc(title)}</h2><p class="card-desc">${esc(t('phases')[phase] || '')} · ${esc(desc)}</p></div>
        <div class="card-actions">
          ${backupChip}
          ${busy && !cancelable ? '<span class="spinner"></span>' : ''}
          ${cancelable ? `<button class="button ghost small" id="cancelButton">${esc(t('cancelRepair'))}</button>` : ''}
        </div>
      </div>
      ${progress}
      <div class="activity" id="activity">${items || `<div class="empty">${esc(t('activityEmpty'))}</div>`}</div>
      ${techBlock}
    </section>`
  }

  function resultCard() {
    const phase = phaseOf(state)
    const ok = phase === 'succeeded'
    const kind = state.failureKind || (phase === 'rolled-back' ? 'rolled-back' : 'not-applied')
    const rollbackFailed = kind === 'rollback-failed'
    const rolled = !ok && kind === 'rolled-back'
    const manualRollback = rolled && state.outcome === 'rolled back'
    const cancelled = !ok && kind === 'cancelled'
    const title = ok
      ? t('resultOk')
      : rollbackFailed
        ? t('resultRollbackFailed')
        : rolled
          ? t('resultRolled')
          : cancelled
            ? t('resultCancelled')
            : t('resultBad')
    const detail = ok
      ? state.install
        ? t('resultInstallDetail')
        : state.recovery
          ? t('resultRecoveryDetail')
          : state.busy
            ? t('resultBusyDetail')
            : state.permissions
              ? t('resultPermDetail')
              : state.journal
                ? t('resultJournalDetail')
                : state.generalFallback
                  ? t('resultGeneralDetail')
                  : t('resultOkDetail')
      : rollbackFailed
        ? t('resultRollbackFailedDetail')
        : rolled
          ? t(manualRollback ? 'resultManualRolledDetail' : 'resultRolledDetail')
          : cancelled
            ? t('resultCancelledDetail')
            : t('resultBadDetail')
    const reason =
      !ok && state.failureDetail
        ? `<p class="result-detail result-reason"><strong>${esc(t('reason'))}</strong> ${esc(state.failureDetail)}</p>`
        : ''
    const rows = []
    if (state.install?.version) rows.push([t('installVersion'), state.install.version])
    if (state.install?.target) rows.push([t('installTarget'), state.install.target])
    if (state.modelRef) rows.push([t('modelUsed'), state.modelRef])
    if (state.backup) rows.push([t('backupArchive'), state.backup.path])
    if (state.backup?.size) rows.push([t('backupSize'), formatBytes(state.backup.size)])
    if (state.backup?.createdAt)
      rows.push([t('backupTime'), new Date(state.backup.createdAt).toLocaleString()])
    if (state.database) rows.push([t('database'), state.database])
    const sha = state.backup?.sha256
      ? `<details class="result-more"><summary>${esc(t('sha'))}</summary><p class="result-detail">${esc(state.backup.sha256)}</p></details>`
      : ''
    const actions = []
    if (ok) actions.push(`<button class="button small" id="launchButton">${esc(t('launchApp'))}</button>`)
    if (ok) actions.push(`<button class="button secondary small" id="finishButton">${esc(t((state.busy || state.permissions) && !state.backup ? 'finishBusy' : 'finish'))}</button>`)
    if (state.reportPath)
      actions.push(`<button class="button ${ok ? 'ghost' : 'secondary'} small" id="reportButton">${esc(t('report'))}</button>`)
    if (state.backup)
      actions.push(`<button class="button ghost small" data-reveal="backup">${esc(t('openBackup'))}</button>`)
    if (state.userData)
      actions.push(`<button class="button ghost small" data-reveal="data">${esc(t('openData'))}</button>`)
    if (state.canRollback)
      actions.push(`<button class="button danger small" id="rollbackButton">${esc(t('rollback'))}</button>`)
    if (state.canCleanup)
      actions.push(`<button class="button ghost small" id="cleanupButton">${esc(t('cleanup'))}</button>`)
    return `<section class="card">
      <div class="result-banner ${ok ? 'ok' : cancelled ? 'warn' : 'bad'}">
        <span class="result-icon">${ok ? ICONS.check : rolled || cancelled ? ICONS.archive : ICONS.x}</span>
        <div>
          <h2 class="result-title">${esc(title)}</h2>
          <p class="result-detail">${esc(detail)}</p>
          ${reason}
          ${
            state.summary
              ? `<details class="result-more"><summary>${esc(state.recovery || state.busy || state.permissions || state.journal || state.modelFree ? t('conclusion') : t('summary'))}</summary><p class="result-detail">${esc(plainText(state.summary))}</p></details>`
              : ''
          }
        </div>
      </div>
      <dl class="kv">${rows.map(([label, value]) => `<dt>${esc(label)}</dt><dd>${esc(value)}</dd>`).join('')}</dl>
      ${sha}
      <div class="inline-actions">${actions.join('')}</div>
    </section>`
  }

  function uploadCard() {
    const upload = state.upload
    if (!upload || !upload.available) return ''
    const uploaded = upload.status === 'uploaded'
    const uploading = upload.status === 'uploading'
    const failed = upload.status === 'failed'
    const consent = uploaded || uploading ? true : uploadConsent
    const status = uploaded
      ? `<div class="upload-status ok">${esc(t('uploadDone').replace('{{id}}', upload.reportId || ''))}${
          upload.reportUrl
            ? ` <a href="${esc(upload.reportUrl)}" target="_blank" rel="noopener noreferrer">${esc(t('uploadView'))}</a>`
            : ''
        }</div>`
      : failed
        ? `<div class="upload-status bad">${esc(upload.error || t('requestFailed'))}</div>`
        : ''
    const consentRow = uploaded
      ? ''
      : `<label class="upload-consent">
          <input type="checkbox" id="uploadConsent" ${consent ? 'checked' : ''} ${uploading ? 'disabled' : ''} />
          <span>${esc(t('uploadConsent'))}</span>
        </label>`
    const action = uploaded
      ? ''
      : `<div class="inline-actions">
          <button class="button small" id="uploadButton" ${consent && !uploading ? '' : 'disabled'}>
            ${uploading ? '<span class="spinner"></span>' : ''}${esc(
              uploading ? t('uploading') : failed ? t('uploadRetry') : t('uploadButton')
            )}
          </button>
        </div>`
    return `<section class="card upload-card">
      <div class="card-head">
        <div>
          <h2 class="card-title">${esc(t('uploadTitle'))}</h2>
          <p class="card-desc">${esc(t('uploadDesc'))}</p>
        </div>
      </div>
      <ul class="upload-list">
        <li>${esc(t('uploadIncludes'))}</li>
        <li>${esc(t('uploadExcludes'))}</li>
      </ul>
      ${status}
      ${consentRow}
      ${action}
      <p class="upload-hint">${esc(t('uploadLocalHint'))}</p>
    </section>`
  }

  async function quitService() {
    if (!confirm(t('quitConfirm'))) return
    try {
      await api('/api/quit', { method: 'POST', body: '{}' })
      showServiceClosed()
      window.close()
    } catch (error) {
      toast(error.message)
    }
  }

  function showServiceClosed() {
    if (shuttingDown) return
    shuttingDown = true
    if (streamAbort) streamAbort.abort()
    setConnection('offline')
    document.querySelector('.shell').classList.add('no-rail')
    el('steps').innerHTML = ''
    el('content').innerHTML = `<section class="card hero">
      <div class="hero-icon">${ICONS.check}</div>
      <h1>${esc(t('closedTitle'))}</h1>
      <p>${esc(t('closedDesc'))}</p>
    </section>`
  }

  function backupFact(label, value) {
    return `<div class="backup-fact"><span>${esc(label)}</span><strong>${esc(value || '—')}</strong></div>`
  }

  function backupChainStatus(status) {
    if (status === 'prefix') return t('backupChainPrefix')
    if (status === 'fork') return t('backupChainFork')
    if (status === 'ahead') return t('backupChainAhead')
    return status || '—'
  }

  function backupChainText(chain) {
    if (!chain || !chain.checked) return t('backupChainUnchecked')
    const parts = [backupChainStatus(chain.status), `${chain.applied}/${chain.bundled}`]
    if (chain.repairable) parts.push(t('backupChainRepairable'))
    return parts.join(' · ')
  }

  function backupResourceChips(resources) {
    return (resources || [])
      .map((resource) => {
        const meta = resource.present
          ? [resource.entries ? String(resource.entries) : '', formatBytes(resource.bytes)].filter(Boolean).join(' · ')
          : '—'
        return `<span class="backup-chip ${resource.present ? 'ok' : 'miss'}">
          <span class="backup-chip-name">${esc(resource.name)}</span>
          <span class="backup-chip-meta">${esc(meta)}</span>
        </span>`
      })
      .join('')
  }

  function backupReportMarkup(report) {
    const blockers = report.blockers || []
    const warnings = report.warnings || []
    const database = report.database
    const current = report.current
    const created = report.metadata?.timestamp
      ? new Date(report.metadata.timestamp).toLocaleString()
      : report.modified
        ? new Date(report.modified).toLocaleString()
        : '—'
    const facts = [
      backupFact(t('backupFormat'), report.format === 'full' ? t('backupFull') : report.format === 'slim' ? t('backupSlim') : report.format),
      backupFact(t('backupCreated'), created),
      backupFact(t('backupFileSize'), formatBytes(report.fileSize)),
      backupFact(t('backupEntries'), String(report.entries || 0)),
      backupFact(t('backupUncompressed'), formatBytes(report.uncompressed))
    ].join('')
    const databaseFacts = database
      ? [
          backupFact(t('backupFileSize'), formatBytes(database.size)),
          backupFact(t('backupQuickCheck'), database.quickCheck || '—'),
          backupFact(t('backupMigrations'), String(database.migrations || 0)),
          database.topics === undefined || database.topics === null ? '' : backupFact(t('backupTopics'), String(database.topics)),
          database.messages === undefined || database.messages === null ? '' : backupFact(t('backupMessages'), String(database.messages)),
          backupFact(t('backupChain'), backupChainText(database.chain))
        ].join('')
      : `<div class="backup-fact wide"><span>${esc(t('backupDatabase'))}</span><strong>${esc(t('backupNoDatabase'))}</strong></div>`
    const currentFacts =
      current && current.exists
        ? [
            backupFact(t('backupFileSize'), formatBytes(current.size)),
            backupFact(t('backupModified'), current.modified ? new Date(current.modified).toLocaleString() : '—'),
            backupFact(t('backupMigrations'), String(current.migrations || 0))
          ].join('')
        : `<div class="backup-fact wide"><span>${esc(t('backupCurrent'))}</span><strong>—</strong></div>`
    const findingBlock = (title, findings) =>
      findings.length
        ? `<div class="backup-section"><div class="section-label">${esc(title)}</div>
            <div class="findings">${findings.map(findingItem).join('')}</div>
          </div>`
        : ''
    return `<div class="backup-report">
      <div class="backup-verdict ${report.restorable ? 'ok' : 'fail'}">
        <span class="backup-verdict-icon">${report.restorable ? ICONS.check : ICONS.x}</span>
        <div>
          <strong>${esc(report.restorable ? t('backupReady') : t('backupBlocked'))}</strong>
          <p>${esc(report.path)}</p>
        </div>
      </div>
      <div class="backup-facts">${facts}</div>
      <div class="backup-chips">${backupResourceChips(report.resources)}</div>
      <div class="backup-section">
        <div class="section-label">${esc(t('backupDatabase'))}</div>
        <div class="backup-facts">${databaseFacts}</div>
      </div>
      <div class="backup-section">
        <div class="section-label" id="backupCurrentLabel">${esc(t('backupCurrent'))}</div>
        <div class="backup-facts">${currentFacts}</div>
        ${current?.dbPath ? `<div class="backup-current-path">${esc(current.dbPath)}</div>` : ''}
      </div>
      ${findingBlock(t('backupBlockers'), blockers)}
      ${findingBlock(t('backupWarnings'), warnings)}
      ${report.restorable ? backupRestoreMarkup(report) : ''}
      <p class="backup-note" id="backupFootNote">${esc(t('backupReadOnly'))} ${esc(t('backupNext'))}</p>
    </div>`
  }

  function backupRestoreMarkup(report) {
    const repairNote = report.database?.chain?.repairable
      ? `<p class="hint">${esc(t('backupRestoreRepairNote'))}</p>`
      : ''
    return `<div class="backup-section backup-restore">
      <div class="section-label">${esc(t('backupRestoreTitle'))}</div>
      <p class="backup-risk">${esc(t('backupRestoreWarning'))}</p>
      ${repairNote}
      <div class="backup-manual">
        <input id="backupRestorePhrase" type="text" spellcheck="false" autocomplete="off" placeholder="${esc(t('backupRestorePhrase'))}" />
        <button class="button small danger" id="backupRestoreButton" type="button" data-path="${esc(report.path)}" disabled>${esc(t('backupRestoreButton'))}</button>
      </div>
      <p class="hint" id="backupRestoreHint"></p>
      <div id="backupRestoreStatus"></div>
    </div>`
  }

  function backupRestoreResultMarkup(result) {
    const backup = result.backup || {}
    return `<div class="backup-verdict ok">
      <span class="backup-verdict-icon">${ICONS.check}</span>
      <div>
        <strong>${esc(result.verified ? t('backupRestored') : t('backupRestoreSkipped'))}</strong>
        ${result.verified && result.boot ? `<p>${esc(result.boot)}</p>` : ''}
      </div>
    </div>
    <div class="backup-facts">
      ${backupFact(t('backupRestoreArchive'), backup.path || '—')}
      ${backupFact(t('backupRestoreReplaced'), String((result.restored || []).length))}
    </div>
    ${result.ledgerRepaired ? `<p class="hint">${esc(t('backupLedgerRepaired'))}</p>` : ''}`
  }

  async function restoreBackup(path) {
    if (backupBusy || !path) return
    const input = el('backupRestorePhrase')
    const button = el('backupRestoreButton')
    const status = el('backupRestoreStatus')
    if (!input || !button || !status) return
    backupBusy = true
    input.disabled = true
    button.disabled = true
    status.innerHTML = `<div class="backup-loading"><span class="spinner"></span><span>${esc(t('backupRestoring'))}</span></div>`
    try {
      const result = await api('/api/backups/restore', {
        method: 'POST',
        body: JSON.stringify({ path, confirm: input.value.trim() })
      })
      status.innerHTML = backupRestoreResultMarkup(result)
      const foot = el('backupFootNote')
      if (foot) foot.textContent = t('backupRestoredNote')
      const currentLabel = el('backupCurrentLabel')
      if (currentLabel) currentLabel.textContent = t('backupCurrentBefore')
      button.remove()
    } catch (error) {
      status.innerHTML = `<div class="backup-loading fail"><strong>${esc(t('backupRestoreFailed'))}</strong><span>${esc(error.message)}</span></div>`
      input.disabled = false
      button.disabled = false
    } finally {
      backupBusy = false
    }
  }

  function renderBackupDiscovery(discovery) {
    el('backupDirValue').textContent = discovery.directory || t('backupNotConfigured')
    const files = discovery.files || []
    if (!files.length) {
      el('backupList').innerHTML = `<div class="empty">${esc(t('backupNoFiles'))}</div>`
      return
    }
    el('backupList').innerHTML = files
      .map(
        (file) => `<button type="button" class="backup-item" data-backup-path="${esc(file.path)}">
          <span class="backup-name">${esc(file.name)}</span>
          <span class="backup-meta">${esc(formatBytes(file.size))} · ${esc(new Date(file.modified).toLocaleString())}</span>
        </button>`
      )
      .join('')
  }

  async function openBackupDialog() {
    el('backupDialog').showModal()
    el('backupPath').value = ''
    el('backupResult').innerHTML = ''
    el('backupDirValue').textContent = '—'
    el('backupList').innerHTML = `<div class="empty">${esc(t('backupReading'))}</div>`
    try {
      renderBackupDiscovery(await api('/api/backups'))
    } catch (error) {
      el('backupList').innerHTML = `<div class="empty">${esc(error.message)}</div>`
    }
  }

  async function inspectBackup(path) {
    if (backupBusy) return
    if (!path) {
      toast(t('backupNoPath'))
      return
    }
    backupBusy = true
    el('backupResult').innerHTML = `<div class="backup-loading"><span class="spinner"></span><span>${esc(t('backupReading'))}</span></div>`
    try {
      const report = await api('/api/backups/inspect', { method: 'POST', body: JSON.stringify({ path }) })
      el('backupResult').innerHTML = backupReportMarkup(report)
    } catch (error) {
      el('backupResult').innerHTML = `<div class="backup-loading fail">${esc(t('backupFailed'))}: ${esc(error.message)}</div>`
    } finally {
      backupBusy = false
    }
  }

  function bind() {
    document.querySelectorAll('.quit-service').forEach((button) => {
      button.addEventListener('click', quitService)
    })
    const noticeLink = el('noticeLink')
    if (noticeLink) {
      noticeLink.addEventListener('click', () => {
        fillNotice()
        el('noticeDialog').showModal()
      })
    }
    document.querySelectorAll('#steps .step.nav').forEach((node) => {
      node.addEventListener('click', () => {
        viewStep = node.dataset.step
        render()
      })
    })

    const prevStep = el('prevStep')
    if (prevStep) {
      prevStep.addEventListener('click', () => {
        const target = stepNeighbor(-1)
        if (!target) return
        viewStep = target
        render()
      })
    }

    const nextStep = el('nextStep')
    if (nextStep) {
      nextStep.addEventListener('click', () => {
        const target = stepNeighbor(1)
        if (!target) return
        viewStep = target
        render()
      })
    }

    const continueButton = el('continueButton')
    if (continueButton) {
      continueButton.addEventListener('click', async () => {
        busyAction = 'prepare'
        render()
        try {
          await api('/api/prepare', { method: 'POST', body: JSON.stringify({ force: true }) })
        } catch (error) {
          toast(error.message)
        } finally {
          busyAction = ''
          render()
        }
      })
    }

    document.querySelectorAll('[data-reveal]').forEach((button) => {
      button.addEventListener('click', async () => {
        try {
          await api('/api/reveal', { method: 'POST', body: JSON.stringify({ target: button.dataset.reveal }) })
        } catch (error) {
          toast(error.message)
        }
      })
    })

    const retryDiagnosis = el('retryDiagnosis')
    if (retryDiagnosis) {
      retryDiagnosis.addEventListener('click', async () => {
        busyAction = 'prepare'
        render()
        try {
          await api('/api/prepare', { method: 'POST', body: JSON.stringify({ force: true }) })
        } catch (error) {
          toast(error.message)
        } finally {
          busyAction = ''
          render()
        }
      })
    }

    const launchButton = el('launchButton')
    if (launchButton) {
      launchButton.addEventListener('click', async () => {
        try {
          await api('/api/launch', { method: 'POST', body: '{}' })
        } catch (error) {
          toast(`${t('launchFailed')}: ${error.message}`)
        }
      })
    }

    const finishButton = el('finishButton')
    if (finishButton) {
      finishButton.addEventListener('click', () => {
        void quitService()
      })
    }

    const prepare = el('prepareButton')
    if (prepare) {
      prepare.addEventListener('click', async () => {
        busyAction = 'prepare'
        render()
        try {
          await api('/api/prepare', { method: 'POST', body: '{}' })
        } catch (error) {
          toast(error.message)
        } finally {
          busyAction = ''
          render()
        }
      })
    }

    document.querySelectorAll('.model-row input[type="radio"]').forEach((input) => {
      input.addEventListener('change', async () => {
        localSelected = input.value
        render()
        try {
          await api('/api/model', { method: 'POST', body: JSON.stringify({ action: 'select', label: input.value }) })
        } catch (error) {
          toast(error.message)
        }
      })
    })

    document.querySelectorAll('.test-model').forEach((button) => {
      button.addEventListener('click', async (event) => {
        event.preventDefault()
        const label = button.dataset.label
        busyAction = `test:${label}`
        render()
        try {
          await api('/api/model', { method: 'POST', body: JSON.stringify({ action: 'validate', label }) })
        } catch (error) {
          toast(error.message)
        } finally {
          busyAction = ''
          render()
        }
      })
    })

    document.querySelectorAll('[data-manual-field]').forEach((input) => {
      input.addEventListener('input', () => {
        manualDraft[input.dataset.manualField] = input.value
      })
    })

    const manualDetails = document.querySelector('.model-manual')
    if (manualDetails) {
      manualDetails.addEventListener('toggle', () => {
        if (manualDetails.dataset.renderOpen === String(manualDetails.open)) return
        manualOpen = manualDetails.open
        manualDetails.dataset.renderOpen = String(manualDetails.open)
      })
    }

    const manualForm = el('manualModelForm')
    if (manualForm) {
      manualForm.addEventListener('submit', async (event) => {
        event.preventDefault()
        if (busyAction === 'manual') return
        const draft = {}
        document.querySelectorAll('[data-manual-field]').forEach((input) => {
          draft[input.dataset.manualField] = input.value
        })
        manualDraft = draft
        const provider = draft.provider.trim()
        const model = draft.model.trim()
        if (!provider || !model) {
          toast(t('manualRequired'))
          const target = el(!provider ? 'manualProvider' : 'manualModel')
          if (target) target.focus()
          return
        }
        busyAction = 'manual'
        render()
        try {
          const result = await api('/api/model', {
            method: 'POST',
            body: JSON.stringify({
              action: 'manual',
              provider,
              model,
              baseUrl: draft.baseUrl.trim(),
              apiKey: draft.apiKey.trim()
            })
          })
          manualDraft = { provider: '', model: '', baseUrl: '', apiKey: '' }
          manualOpen = null
          localSelected = (result && result.label) || ''
        } catch (error) {
          toast(error.message)
        } finally {
          busyAction = ''
          render()
        }
      })
    }

    document.querySelectorAll('.mode').forEach((button) => {
      button.addEventListener('click', async () => {
        try {
          await api('/api/mode', { method: 'POST', body: JSON.stringify({ mode: button.dataset.mode }) })
        } catch (error) {
          toast(error.message)
        }
      })
    })

    const generalFallbackBox = el('generalFallback')
    if (generalFallbackBox) {
      generalFallbackBox.addEventListener('change', () => {
        generalFallback = generalFallbackBox.checked
        render()
      })
    }

    const startButton = el('startButton')
    if (startButton) {
      startButton.addEventListener('click', async () => {
        busyAction = 'start'
        render()
        try {
          await api('/api/start', {
            method: 'POST',
            body: JSON.stringify({
              model: selectedLabel(state),
              mode: state.backupMode,
              confirmed: true,
              generalFallback: generalFallbackEligible() && generalFallback
            })
          })
          generalFallback = false
        } catch (error) {
          busyAction = ''
          render()
          toast(error.message)
        }
      })
    }

    const reportButton = el('reportButton')
    if (reportButton) {
      reportButton.addEventListener('click', async () => {
        try {
          const response = await fetch('/api/report', { headers: { Authorization: `Bearer ${token}` } })
          if (!response.ok) throw new Error(await response.text())
          const blob = await response.blob()
          const disposition = response.headers.get('Content-Disposition') || ''
          const match = disposition.match(/filename=([^;]+)/)
          const link = document.createElement('a')
          link.href = URL.createObjectURL(blob)
          link.download = match ? match[1].trim() : 'cherry-studio-doctor-report.md'
          link.click()
          setTimeout(() => URL.revokeObjectURL(link.href), 3000)
        } catch (error) {
          toast(error.message)
        }
      })
    }

    const consentBox = el('uploadConsent')
    const uploadButton = el('uploadButton')
    if (consentBox) {
      consentBox.addEventListener('change', () => {
        uploadConsent = consentBox.checked
        if (uploadButton) uploadButton.disabled = !uploadConsent
      })
    }
    if (uploadButton) {
      uploadButton.addEventListener('click', async () => {
        if (!uploadConsent) return
        uploadButton.disabled = true
        try {
          await api('/api/diagnostics/upload', { method: 'POST', body: JSON.stringify({ consent: true }) })
        } catch (error) {
          uploadButton.disabled = false
          toast(error.message)
        }
      })
    }

    const rollbackButton = el('rollbackButton')
    if (rollbackButton) {
      rollbackButton.addEventListener('click', async () => {
        if (!confirm(t('rollbackConfirm'))) return
        try {
          await api('/api/rollback', { method: 'POST', body: '{}' })
        } catch (error) {
          toast(error.message)
        }
      })
    }

    const cleanupButton = el('cleanupButton')
    if (cleanupButton) {
      cleanupButton.addEventListener('click', async () => {
        if (!confirm(t('cleanupConfirm'))) return
        try {
          await api('/api/cleanup', { method: 'POST', body: JSON.stringify({ keepBackup: true }) })
          toast(t('cleanupDone'))
        } catch (error) {
          toast(error.message)
        }
      })
    }

    const cancelButton = el('cancelButton')
    if (cancelButton) {
      cancelButton.addEventListener('click', async () => {
        if (!confirm(t('cancelConfirm'))) return
        cancelButton.disabled = true
        try {
          await api('/api/cancel', { method: 'POST', body: '{}' })
        } catch (error) {
          cancelButton.disabled = false
          toast(error.message)
        }
      })
    }

    const activity = el('activity')
    if (activity) {
      activity.scrollTop = activity.scrollHeight
    }
  }

  function connect() {
    if (streamAbort) streamAbort.abort()
    const controller = new AbortController()
    streamAbort = controller
    setConnection('connecting')
    fetch('/api/events', {
      headers: { Authorization: `Bearer ${token}` },
      signal: controller.signal
    })
      .then(async (response) => {
        if (response.status === 401) {
          setConnection('offline')
          toast(t('authFailed'))
          return
        }
        if (!response.ok || !response.body) throw new Error('stream unavailable')
        setConnection('online')
        const reader = response.body.getReader()
        const decoder = new TextDecoder()
        let buffer = ''
        for (;;) {
          const { value, done } = await reader.read()
          if (done) break
          buffer += decoder.decode(value, { stream: true })
          let index = buffer.indexOf('\n\n')
          while (index >= 0) {
            const chunk = buffer.slice(0, index)
            buffer = buffer.slice(index + 2)
            const data = chunk
              .split('\n')
              .filter((line) => line.startsWith('data:'))
              .map((line) => line.slice(5).trim())
              .join('\n')
            if (data) {
              try {
                state = JSON.parse(data)
                render()
              } catch {
                /* ignore malformed frames */
              }
            }
            index = buffer.indexOf('\n\n')
          }
        }
      })
      .catch((error) => {
        if (error.name === 'AbortError') return
        setConnection('offline')
      })
      .finally(() => {
        if (!controller.signal.aborted) setTimeout(connect, 2000)
      })
  }

  function maximizeAppWindow() {
    // Chrome app windows honour resizeTo while tabs ignore it.
    if (!window.matchMedia?.('(display-mode: standalone)').matches) return
    window.moveTo(0, 0)
    window.resizeTo(screen.availWidth, screen.availHeight)
  }

  async function bootstrap() {
    applyLocale()
    maximizeAppWindow()
    if (!token) {
      el('content').innerHTML = `<section class="card"><div class="empty">${esc(t('authFailed'))}</div></section>`
      return
    }
    try {
      state = await api('/api/state')
      if (!storedLocale && (state.locale === 'zh' || state.locale === 'en')) locale = state.locale
      render()
    } catch (error) {
      toast(error.message)
      return
    }
    connect()
  }

  setInterval(() => {
    document.querySelectorAll('[data-elapsed]').forEach((node) => {
      node.textContent = elapsedText()
    })
  }, 1000)

  document.querySelectorAll('[data-locale]').forEach((node) => {
    node.addEventListener('click', () => {
      locale = node.dataset.locale
      localStorage.setItem('doctor.locale', locale)
      applyLocale()
      if (state) render()
    })
  })

  const menuButton = el('menuButton')
  const menuPanel = el('menuPanel')
  const closeMenu = () => {
    menuPanel.hidden = true
    menuButton.setAttribute('aria-expanded', 'false')
  }
  menuButton.addEventListener('click', (event) => {
    event.stopPropagation()
    menuPanel.hidden = !menuPanel.hidden
    menuButton.setAttribute('aria-expanded', menuPanel.hidden ? 'false' : 'true')
  })
  document.addEventListener('click', closeMenu)
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape') closeMenu()
  })

  el('quitButton').addEventListener('click', () => {
    closeMenu()
    void quitService()
  })

  el('backupButton').addEventListener('click', () => {
    closeMenu()
    void openBackupDialog()
  })

  const noticeDialog = el('noticeDialog')
  const dismissNotice = () => noticeDialog.close()
  el('noticeClose').addEventListener('click', dismissNotice)
  el('noticeDismiss').addEventListener('click', dismissNotice)
  noticeDialog.addEventListener('click', (event) => {
    if (event.target !== noticeDialog) return
    const box = noticeDialog.getBoundingClientRect()
    const inside =
      event.clientX >= box.left &&
      event.clientX <= box.right &&
      event.clientY >= box.top &&
      event.clientY <= box.bottom
    if (!inside) dismissNotice()
  })

  const backupDialog = el('backupDialog')
  const closeBackup = () => backupDialog.close()
  el('backupClose').addEventListener('click', closeBackup)
  el('backupDismiss').addEventListener('click', closeBackup)
  backupDialog.addEventListener('click', (event) => {
    if (event.target !== backupDialog) return
    const box = backupDialog.getBoundingClientRect()
    const inside =
      event.clientX >= box.left &&
      event.clientX <= box.right &&
      event.clientY >= box.top &&
      event.clientY <= box.bottom
    if (!inside) closeBackup()
  })
  el('backupInspect').addEventListener('click', () => {
    void inspectBackup(el('backupPath').value.trim())
  })
  el('backupPath').addEventListener('keydown', (event) => {
    if (event.key === 'Enter') {
      event.preventDefault()
      void inspectBackup(el('backupPath').value.trim())
    }
  })
  el('backupList').addEventListener('click', (event) => {
    const item = event.target.closest('[data-backup-path]')
    if (!item) return
    el('backupPath').value = item.dataset.backupPath
    void inspectBackup(item.dataset.backupPath)
  })
  el('backupResult').addEventListener('input', (event) => {
    if (event.target.id !== 'backupRestorePhrase') return
    const button = el('backupRestoreButton')
    const hint = el('backupRestoreHint')
    if (!button) return
    const value = event.target.value.trim()
    const matches = locale === 'zh' ? value === restorePhrase() : value.toUpperCase() === restorePhrase()
    button.disabled = !matches || backupBusy
    if (hint) {
      hint.textContent = value && !matches ? t('backupRestoreMismatch') : ''
      hint.className = matches ? 'hint valid' : 'hint'
    }
  })
  el('backupResult').addEventListener('click', (event) => {
    const button = event.target.closest('#backupRestoreButton')
    if (!button) return
    void restoreBackup(button.dataset.path)
  })

  void bootstrap()
})()
