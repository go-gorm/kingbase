# 兼容性与使用限制

[使用示例](usage.zh-CN.md) · [已验证的 gokb 驱动](installation.zh-CN.md)

下列说明适用于 GORM v1.31.2 和安装指南中列出的金仓版本。使用回填字段、查询结果或影响行数前，请先检查执行错误。

## 冲突处理与回填

批量写入使用 `DoNothing` 且只返回部分列时，方言按完整主键将返回行与输入匹配。被跳过的输入保留原值。支持整数、字符串和复合主键。单行批次可直接回填唯一返回行，包括 `CreateInBatches` 只剩一条记录的末批。为缺失的整数自增主键分配值时，序列可能出现空洞。

- 结构体切片使用 `DoNothing` 并显式指定 `RETURNING *` 时，结果为实际写入的记录。map 切片会保留输入长度、顺序和原 map 引用，被跳过的条目保持原值。
- 生成插入语句时，请用 `map[string]any`、`[]map[string]any` 或这两种类型的指针。不支持自定义的命名 map 或切片类型、map 数组、`[]map[string]string` 和以 map 指针为元素的切片。
- 批量更新冲突的 map，或使用带 `Where` 的 `DoUpdates` 并需回填时，应提供模型并显式指定 `OnConflict.Columns`。这些列应组成唯一键，值须完整、非 NULL、批内不重复，且不能在更新时被改写。仅提供约束名无法确定输入中的匹配列。
- 被跳过的父记录不会自动获取已有主键，保存关联记录前应先确定外键值。

无法安全匹配时，可用 `errors.Is(err, kingbase.ErrReturningMapping)` 识别回填错误。
重复主键、服务器端表达式、改写主键的触发器、缺失模型信息以及预构建的批量 SQL 都可能导致无法匹配。
返回稳定标量的 `driver.Valuer` 可用于主键。使用 `MapColumns` 时还应核对主键是否映射到了其他字段。

建议先按业务规则去重，或单独接收数据库实际返回的行。若已持有普通显式主键，且无需回填其他字段，可只返回主键。

```go
result := db.Clauses(
    clause.OnConflict{DoNothing: true},
    clause.Returning{Columns: []clause.Column{{Name: "id"}}},
).Create(&input)
if result.Error != nil {
    return result.Error
}
```

回填错误可能发生在写入后的扫描阶段。自行管理事务或关闭默认事务时，请根据执行结果处理回滚。
开启 `TranslateError` 后，仍可用 `errors.Is` 和 `errors.As` 检查回填错误和底层原因。

### 影响行数与默认值

切片 `Save` 会请求 `UpdateAll`。当只选择主键时，GORM 可能改用 `DoNothing`。
例如数据库中已有 ID 11，本批写入 11 和 12，此时实际插入 1 行，影响行数为 1。如果确实更新 1 行并新增 1 行，影响行数为 2。在上述带 `RETURNING` 的 `UpdateAll` 冲突写入中，`gorm.WithResult()` 可统计单次泛型 `CreateInBatches` 调用中各批次的影响行数合计。普通批量插入请读取传统接口 `db.CreateInBatches` 返回的 `RowsAffected`。

同一批次包含多行且没有可插入列时，方言在写入前返回 `gorm.ErrInvalidData`。批量空 map、经 `Select` 或 `Omit` 排除全部列的输入都可能触发该错误。如需逐行写入默认值，可用 `CreateInBatches(input, 1)`。

## 并发与事务

共享根连接池时，请使用[独立会话和输入](usage.zh-CN.md#并发写入)。各 goroutine 应分别持有记录、关联切片和更新参数。并发修改同一业务键时，可使用数据库原子操作或事务控制。

Oracle 模式下，普通 `DoUpdates` 可从模型中推断唯一的候选键。模型有多个候选键时，应显式指定 `Columns` 或适用的 `OnConstraint`。部分索引、表达式索引和前缀索引无法证明整列唯一。请确认库中存在相应的唯一键。

请串行迁移，并在多个应用实例间协调执行顺序。对同一模型并行调用 `AutoMigrate` 可能同时改写 GORM 共享的索引元数据。
同一事务内请先读完并关闭当前结果集，再执行下一条查询。同一物理连接上交错读取可能触发 `unexpected Parse response` 等协议错误。独立的并行任务应使用池中的不同连接。

## 模式与表结构变更

如果后续步骤失败，`AutoMigrate` 已完成的 DDL 可能保留。对于支持事务的操作，可从事务回调中返回迁移错误。正式执行前，请使用实际对象验证回滚行为。

```go
err := db.Transaction(func(tx *gorm.DB) error {
    return tx.AutoMigrate(&User{}, &Order{})
})
```

### 确认对象归属

跨模式操作时，请在表名中写明模式，如 `db.Migrator().RenameIndex("tenant.orders", "idx_code", "idx_new")`。索引名和新名称单独传入。删除或重命名索引时，如果索引属于其他表或模式，操作会报错。

对上述索引操作和模型唯一约束的移除，未限定的表按 `CURRENT_SCHEMA()` 定位。方言在同一事务中先获取目标表的 `SHARE UPDATE EXCLUSIVE` 锁，再查目录并执行 DDL。请及时结束外层事务。`DryRun` 仍可能读取目录，但不加上述锁，也不执行变更。

创建关联外键时，父表的显式模式用于被引用端。未限定模式的子表或中间表按当前模式定位。

### 约束与索引

- 外键应引用主键或唯一键。父表主键为 `(id, locale)` 时，仅引用 `id` 可能返回 SQLSTATE `42830`。请引用完整键，或在业务允许时为 `id` 建立唯一约束。`DisableForeignKeyConstraintWhenMigrating` 影响后续建约束操作，已有约束会保留。
- 外键引用的列已有匹配的普通唯一索引时，可通过 `UNIQUE USING INDEX` 挂接为唯一约束。列名、顺序和数量必须完全一致。带条件、表达式或前缀长度的索引不能复用。单独声明 `uniqueIndex` 不会触发约束转换。
- 为已有列添加 `unique` 时，可复用单列唯一约束或挂接符合条件的索引。新约束名称被占用时迁移报错。移除 `unique` 时，只删除目标表上按 GORM 命名规则创建且仅约束该列的唯一约束。自定义名称请显式调用 `DropConstraint`。
- `GetIndexes` 返回名称、有序键项、主键和唯一标记，`Option()` 返回已保存的存储参数。若需重建索引，请另查目录中的谓词、注释、排序和访问方法。

### MySQL 模式的字符串长度

新建表或新增列时，未指定类型和长度的字符串使用 `uniqueIndex` 或 `index:,unique` 均生成 `varchar(191)`，命名索引和复合索引也适用。需要更大容量时，请指定足够的长度，例如 `gorm:"size:320;uniqueIndex"`。某些实例设置下，超长值可能被截短并产生告警。

未指定长度和类型的 `uniqueIndex` 字符串列原本为 `longtext` 时，`AutoMigrate` 保留原类型。显式指定类型、长度或直接调用 `AlterColumn` 可能改变列定义。缩短前请检查存量数据的长度和唯一性。

```sql
SELECT MAX(CHAR_LENGTH(email)) AS max_chars,
       COUNT(CASE WHEN CHAR_LENGTH(email) > 191 THEN 1 END) AS over_limit
FROM tenant.accounts;
```

### 列注释和索引注释

已有列没有注释时，`ColumnType.Comment()` 返回 `("", true)`。已有非主键列仅调整注释时，方言执行 `COMMENT ON COLUMN`。去掉标签会清除原注释，重复迁移相同定义不会重写注释。

预演带注释的 `CreateIndex` 时，Oracle 模式单独生成写注释语句，MySQL 模式在建索引语句中包含注释。Oracle 实际执行时两条语句在同一事务内完成。

## 数据库特有的值处理

### Oracle 空字符串

`ora_input_emptystr_isnull=on` 时，空字符串会转为 NULL。可用指针或 `sql.NullString` 表达可空值，查询时使用 `IS NULL`。该行为会影响默认值、比较、唯一性、关联和序列化。比较目录中的默认值时，未加引号的 `NULL` 与字符串 `'NULL'` 含义不同。

业务必须区分空串和 NULL 时，可在 Oracle 连接串中设置 `ora_input_emptystr_isnull=off` 并重新验证。
应对池中新建的连接统一配置。单次 `SET` 或 `SHOW` 只能影响或核对一条物理连接。见[金仓 Oracle 兼容参数说明](https://help.kingbase.com.cn/v9/development/sql-plsql/compatibility-parameter/compatible-Oracle.html)。

### MySQL 枚举值

`enable_ci=on` 时，`Alpha` 和 `alpha` 等仅大小写不同的枚举值可能在系统目录中冲突。
可用 `errors.Is(err, kingbase.ErrEnumLabelConflict)` 判断，并查看gokb 返回的原始错误。调整模型前请先与厂商核实实例配置。

## 构造查询

### 泛型查询与连接池

泛型查询建议使用结构体类型，如 `gorm.G[User](db)`。在 GORM v1.31.2 中，`gorm.G[*User]` 等指针类型调用 `Row` 或 `Rows` 可能产生 `gorm.ErrInvalidValue`。动态表名应在泛型链中指定。结果列名和接收字段不一致时，使用列别名或 `MapColumns`。

```go
var result struct{ Name string }
err := db.MapColumns(map[string]string{"display_value": "name"}).
    Raw("SELECT 'value' AS display_value").Scan(&result).Error
```

通过 `Config.Conn` 传入的连接池由调用方关闭，自动 Ping 失败时也由调用方负责。默认情况下方言负责首次 Ping 并避免 GORM 重复检查。每次调用 `gorm.Open` 请使用独立的 `gorm.Config`。

### 占位符与错误处理

字符串、标识符或注释含有类似占位符的文本时，请使用 `kingbase.Raw`、`kingbase.Exec` 或 `kingbase.Expr`。
这些入口可识别双写引号、转义字符串、q 引用、美元引用、行注释和嵌套块注释。SQL 语法仍需符合目标模式。建议文本使用单引号，MySQL 标识符使用反引号。

- 外部输入应作为完整值绑定。普通 GORM 模板可能在进入方言前就被改写。优化提示或可执行注释内含危险绑定符号、标识符引号含义不明、引用或注释未闭合时，可能返回 `kingbase.ErrSQLCompatibility`。
- 新模板保留模型、表、上下文和事务。传入会话已有错误时，方言保留原错误。修正参数后，请从未出错的会话重新构建。
- 模板为空、缺少参数、位置越界、多余位置值和子查询无效都会报错。普通可空标量可用 nil 表示 NULL。空的子查询或表达式指针无效。
- 请检查 `Row().Scan` 或 `Row().Err()`、`Rows` 的第二个返回值，以及 `Scan`、`Find`、`Exec` 等操作的 `.Error`。`DryRun` 下检查构建结果与错误。`Where` 中的表达式会在构建查询时求值。
- 本地构建失败的语句不会发往数据库。收到服务端错误后，应视情况回滚事务或恢复到保存点。写入结果不明确时避免自动重试。

### MySQL 会话变量

未加引号的 `@name` 只在提供同名值时绑定，值为 nil 也算已提供。否则按会话变量处理。`@@version` 和 `@@session.xxx` 保留系统变量含义。缺少 `:name` 的绑定值仍会报错。

相关操作应使用同一物理连接。使用前先初始化变量，不依赖事务回滚清除变量。即使开启了 `PrepareStmt`，无绑定的变量语句也会直接执行。
原生变量与绑定值混用（如 `SET @v = ?`），或在需要预编译读取过程结果的 `CALL` 中使用未绑定的原生变量时，会返回 `kingbase.ErrSQLCompatibility`。可先单独读取变量，再将读取的值绑定到后续语句。不要把外部输入拼入 SQL。

## 多语句查询

对于不带参数的多条 `SELECT`、`VALUES` 或 `SHOW`，方言按顺序执行，保留空结果集和列元数据。
已有事务时复用该事务，否则开启事务以固定物理连接。提前关闭结果集仍会处理剩余查询。`Row().Scan` 和 `Scan` 只读取第一组结果。请检查扫描、遍历和关闭时的错误。

只有空片段和普通注释可以跳过。遇到独立的数字、字符串、优化提示或可执行注释时，方言将原始批次整体发给金仓判断。例如 `SELECT 1; 123; SELECT 2` 在两种模式下都返回语法错误 `42601`。

带绑定参数的批次、`WITH`、过程语句块、事务控制以及混合 DDL 或 DML 不走上述拆分逻辑。查询也可能产生副作用，请避免自动重试。

## 存储过程输出与多结果集

读取单条 `CALL` 的结果时，方言使用预编译查询。请先读完或关闭结果集，再读取 OUT 参数或复用连接。切换结果集前，方言会先消费当前组，也能处理首组为空的情况。

纯 OUT 接收类型为 `sql.NullInt64`、`sql.NullString`、`sql.NullBool` 或 `sql.NullFloat64` 时，每次调用使用独立的初始空值，在 `Exec` 成功或结果流成功关闭后回填。INOUT、与 INOUT 共用接收变量的 OUT 及其他类型由 gokb 驱动处理。

直接调用 gokb 时不会经过上述处理。直连时请先遍历当前组至 `Next` 返回 false，再调用 `NextResultSet`。检查 `Rows.Err()` 和 `Rows.Close()`。参见[原生诊断](testing.zh-CN.md#gokb-原生诊断)和[存储过程示例](examples/README.zh-CN.md#存储过程调用)。
