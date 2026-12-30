export default {
  // Home Page
  home: {
    viewOnGithub: '在 GitHub 上查看',
    viewDocs: '快速接入',
    docs: '快速接入',
    tutorial: '接入教程',
    contact: '联系方式',
    stage: {
      title: '稳定接入',
      subtitle: '全球顶级大模型',
      welcome: '欢迎使用 {site} API',
      siteLead: '在控制台创建 API 密钥，选择适合项目的分组。使用本站的接入地址，即可在命令行工具或应用中调用分组支持的模型。',
      lead: '一个 API Key 即可调用分组内的 Claude、ChatGPT、Gemini、Grok 等模型。每 $1 站内额度按 ¥1 计价，用多少付多少，充值余额永不过期。',
      creditRate: '¥1 = $1 计价',
      payAsYouGo: '按量计费',
      noExpiry: '余额永不过期',
      choose: '切换角色',
      turn: '和 {name} 打招呼',
      gestures: '点击收集爱心，连点加速旋转，长按可拖动转身，左右滑动切换人物。',
      previous: '上一位角色',
      next: '下一位角色',
      services: '服务特点',
      help: '常见问题',
      faqTitle: '常见问题',
      tools: '用你熟悉的工具',
      setup: '在控制台选择分组并创建 API 密钥。复制对应配置，把 YOUR_API_KEY 换成自己的密钥。',
      copyAddress: '复制 API 地址',
      copyCode: '复制当前示例',
      flow: '从接入到用量，一处管理',
      connect: '一个接入地址',
      connectText: '按客户端选择配置，接入命令行工具或自己的程序。',
      switch: '按分组选择模型',
      switchText: '为不同项目创建独立密钥，按需选择可用模型。',
      failover: '多账号自动切换',
      failoverText: '上游连接失败时，可重试的请求自动切换到同组可用账号。',
      usage: '查看使用记录',
      usageText: '按模型与时间查询每次请求的用量和费用。',
      guide: '查看接入教程',
      pricingQuestion: '价格是怎么计算的？',
      pricingAnswer: '文本模型按实际用量、模型单价和分组倍率计费。例如，某模型的官方输入单价为每百万 Token $4，分组按此单价的 0.25 倍计费。输入 100 万 Token 就扣 $1 站内额度，相当于 ¥1。输出和缓存按各自单价另计。',
      personalQuestion: '使用会影响我自己的账号吗？',
      personalAnswer: '不会占用你个人 ChatGPT 或 Claude 账号的额度。请求由平台的上游账号转发，你只需使用本站生成的 API Key，无需提供个人账号的密码或密钥。',
      providerQuestion: '和直接使用官方有什么区别？',
      providerAnswer: '本站支持人民币充值，按分组倍率计费。使用兼容 OpenAI 或 Anthropic 接口的工具和 SDK 时，通常只需更换 API 地址和密钥。一个 API Key 可以调用所在分组支持的多款模型。',
      balanceQuestion: '余额会过期吗？',
      balanceAnswer: '充值余额永不过期，按实际用量扣费，无需包月。订阅套餐、试用权益和未使用的兑换码可能有各自的有效期。',
      q1: '在哪里创建 API 密钥？',
      a1: '登录控制台，打开「API 密钥」，选择分组并创建密钥。请妥善保存，不要放进公开代码。',
      q2: '接入地址需要加 /v1 吗？',
      a2: 'Claude Code 使用基础地址。OpenAI SDK 通常需要 /v1，客户端自动添加时请勿重复填写。',
      q3: '为什么有些模型无法使用？',
      a3: '每个密钥绑定的分组可能不同。请检查分组、模型 ID、余额和订阅状态。',
      top: '回到顶部'
    },
    switchToLight: '切换到浅色模式',
    switchToDark: '切换到深色模式',
    dashboard: '控制台',
    login: '登录',
    registerNow: '立即注册',
    goToDashboard: '进入控制台',
    // 新增：面向用户的价值主张
    heroSubtitle: '一个密钥，畅用多个 AI 模型',
    heroDescription: '无需管理多个订阅账号，一站式接入 Claude、GPT 等主流 AI 服务',
    tags: {
      subscriptionToApi: '订阅转 API',
      stickySession: '会话保持',
      realtimeBilling: '按量计费'
    },
    // 用户痛点区块
    painPoints: {
      title: '你是否也遇到这些问题？',
      items: {
        expensive: {
          title: '订阅费用高',
          desc: '每个 AI 服务都要单独订阅，每月支出越来越多'
        },
        complex: {
          title: '多账号难管理',
          desc: '不同平台的账号、密钥分散各处，管理起来很麻烦'
        },
        unstable: {
          title: '服务不稳定',
          desc: '单一账号容易触发限制，影响正常使用'
        },
        noControl: {
          title: '用量无法控制',
          desc: '不知道钱花在哪了，也无法限制团队成员的使用'
        }
      }
    },
    // 解决方案区块
    solutions: {
      title: '我们帮你解决',
      subtitle: '简单三步，开始省心使用 AI'
    },
    features: {
      unifiedGateway: '一键接入',
      unifiedGatewayDesc: '获取一个 API 密钥，即可调用所有已接入的 AI 模型，无需分别申请。',
      multiAccount: '稳定可靠',
      multiAccountDesc: '智能调度多个上游账号，自动切换和负载均衡，告别频繁报错。',
      balanceQuota: '用多少付多少',
      balanceQuotaDesc: '按实际使用量计费，支持设置配额上限，团队用量一目了然。'
    },
    // 优势对比
    comparison: {
      title: '为什么选择我们？',
      headers: {
        feature: '对比项',
        official: '官方订阅',
        us: '本平台'
      },
      items: {
        pricing: {
          feature: '付费方式',
          official: '固定月费，用不完也付',
          us: '按量付费，用多少付多少'
        },
        models: {
          feature: '模型选择',
          official: '单一服务商',
          us: '多模型随意切换'
        },
        management: {
          feature: '账号管理',
          official: '每个服务单独管理',
          us: '统一密钥，一站管理'
        },
        stability: {
          feature: '服务稳定性',
          official: '单账号易触发限制',
          us: '多账号池，自动切换'
        },
        control: {
          feature: '用量控制',
          official: '无法限制',
          us: '可设配额、查明细'
        }
      }
    },
    providers: {
      title: '已支持的 AI 模型',
      description: '一个 API，多种选择',
      supported: '已支持',
      soon: '即将推出',
      claude: 'Claude',
      more: '更多'
    },
    // CTA 区块
    cta: {
      title: '准备好开始了吗？',
      description: '注册即可获得免费试用额度，体验一站式 AI 服务',
      button: '免费注册'
    },
    footer: {
      allRightsReserved: '保留所有权利。'
    }
  },

  // Key Usage Query Page
  keyUsage: {
    title: 'API Key 用量查询',
    subtitle: '输入您的 API Key 以查看实时消费金额与使用状态',
    placeholder: 'sk-ant-mirror-xxxxxxxxxxxx',
    query: '查询',
    querying: '查询中...',
    privacyNote: '您的 Key 仅在浏览器本地处理，不会被存储',
    dateRange: '统计范围:',
    dateRangeToday: '今日',
    dateRange7d: '7 天',
    dateRange30d: '30 天',
    dateRange90d: '90 天',
    dateRangeCustom: '自定义',
    apply: '应用',
    used: '已使用',
    detailInfo: '详细信息',
    tokenStats: 'Token 统计',
    dailyDetail: '按日明细',
    modelStats: '模型用量统计',
    // Table headers
    date: '日期',
    model: '模型',
    requests: '请求数',
    inputTokens: '输入 Tokens',
    outputTokens: '输出 Tokens',
    cacheCreationTokens: '缓存创建',
    cacheReadTokens: '缓存读取',
    cacheWriteTokens: '缓存写入',
    totalTokens: '总 Tokens',
    cost: '费用',
    // Status
    quotaMode: 'Key 限额模式',
    walletBalance: '钱包余额',
    // Ring card titles
    totalQuota: '总额度',
    limit5h: '5 小时限额',
    limitDaily: '日限额',
    limit7d: '7 天限额',
    limitWeekly: '周限额',
    limitMonthly: '月限额',
    // Detail rows
    remainingQuota: '剩余额度',
    expiresAt: '过期时间',
    todayExpires: '(今日到期)',
    daysLeft: '({days} 天)',
    usedQuota: '已用额度',
    resetNow: '即将重置',
    subscriptionType: '订阅类型',
    billingType: '计费方式',
    subscriptionExpires: '订阅到期',
    // Usage stat cells
    todayRequests: '今日请求',
    todayInputTokens: '今日输入',
    todayOutputTokens: '今日输出',
    todayTokens: '今日 Tokens',
    todayCacheCreation: '今日缓存创建',
    todayCacheRead: '今日缓存读取',
    todayCost: '今日费用',
    rpmTpm: 'RPM / TPM',
    totalRequests: '累计请求',
    totalInputTokens: '累计输入',
    totalOutputTokens: '累计输出',
    totalTokensLabel: '累计 Tokens',
    totalCacheCreation: '累计缓存创建',
    totalCacheRead: '累计缓存读取',
    totalCost: '累计费用',
    avgDuration: '平均耗时',
    // Messages
    enterApiKey: '请输入 API Key',
    querySuccess: '查询成功',
    queryFailed: '查询失败',
    queryFailedRetry: '查询失败，请稍后重试',
    noDailyUsage: '暂无按日用量数据',
  },

  // Setup Wizard
  setup: {
    title: 'Sub2API 安装向导',
    description: '配置您的 Sub2API 实例',
    database: {
      title: '数据库配置',
      description: '连接到您的 PostgreSQL 数据库',
      host: '主机',
      port: '端口',
      username: '用户名',
      password: '密码',
      databaseName: '数据库名称',
      sslMode: 'SSL 模式',
      passwordPlaceholder: '密码',
      ssl: {
        disable: '禁用',
        require: '要求',
        verifyCa: '验证 CA',
        verifyFull: '完全验证'
      }
    },
    redis: {
      title: 'Redis 配置',
      description: '连接到您的 Redis 服务器',
      host: '主机',
      port: '端口',
      username: '用户名（可选）',
      password: '密码（可选）',
      database: '数据库',
      usernamePlaceholder: '默认用户留空',
      passwordPlaceholder: '密码',
      enableTls: '启用 TLS',
      enableTlsHint: '连接 Redis 时使用 TLS（公共 CA 证书）'
    },
    admin: {
      title: '管理员用户',
      description: '创建管理员用户',
      email: '邮箱',
      password: '密码',
      confirmPassword: '确认密码',
      passwordPlaceholder: '至少 8 个字符',
      confirmPasswordPlaceholder: '确认密码',
      passwordMismatch: '密码不匹配'
    },
    ready: {
      title: '准备安装',
      description: '检查您的配置并完成安装',
      database: '数据库',
      redis: 'Redis',
      adminEmail: '管理员邮箱'
    },
    status: {
      testing: '测试中...',
      success: '连接成功',
      testConnection: '测试连接',
      installing: '安装中...',
      completeInstallation: '完成安装',
      completed: '安装完成！',
      redirecting: '正在跳转到登录页面...',
      restarting: '服务正在重启，请稍候...',
      timeout: '服务重启时间超出预期，请手动刷新页面。'
    }
  },

  // Common
}
