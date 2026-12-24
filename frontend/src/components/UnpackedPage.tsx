import React, {useCallback, useEffect, useMemo, useRef, useState} from "react";
import {Button, Card, Checkbox, Dropdown, Input, Modal, Select, Skeleton, Space, Splitter, Table, Tag, Tooltip, Typography,} from "antd";
import {DownOutlined, InboxOutlined, SwapOutlined} from "@ant-design/icons";
import {useTranslation} from "react-i18next";
import {useLocation, useNavigate} from "react-router-dom";
import {
    AbaExplorerService,
    App as AppService,
    ConvertService,
} from "../../bindings/github.com/MeidoPromotionAssociation/ABA_EXPLORER/internal";
import type {
    ConvertOutcome,
    UnpackedFile,
} from "../../bindings/github.com/MeidoPromotionAssociation/ABA_EXPLORER/internal/models";
import PathHeader from "./common/PathHeader";
import EmptyState from "./common/EmptyState";
import VirtualTable, {VirtualColumn} from "./common/VirtualTable";
import FilePreviewPanel from "./unpacked/FilePreviewPanel";
import {setUnpackedDir, useWorkspace} from "../hooks/workspace";
import {useProvideOpenAction} from "../hooks/openAction";
import {useDebouncedValue} from "../hooks/useDebouncedValue";
import {openInModEditor} from "../hooks/modEditor";
import {TargetOrder, typeColor} from "../utils/consts";
import {appMessage as message, describeError} from "../utils/feedback";
import {baseName, fileExtension, formatBytes, formatNumber} from "../utils/format";
import {UnpackedFileTableWidthsKey} from "../utils/LocalStorageKeys";

const {Text} = Typography;

/** sameFilePath 忽略斜杠方向与大小写比较两个文件路径，用于拖入单文件后在列表中定位它 */
function sameFilePath(left: string, right: string): boolean {
    return left.replace(/\\/g, "/").toLowerCase() === right.replace(/\\/g, "/").toLowerCase();
}

/**
 * UnpackedPage 解包目录浏览与转换页
 * 解包产物按 Unity 类型分成一级目录（Texture2D、TextAsset、Mesh…），
 * 左侧列表可多选后批量转换，右侧展示选中文件的预览与可用转换目标
 */
const UnpackedPage: React.FC = () => {
    const {t} = useTranslation();
    const navigate = useNavigate();
    const location = useLocation();
    const {unpackedDir} = useWorkspace();
    const [files, setFiles] = useState<UnpackedFile[]>([]);
    const [loading, setLoading] = useState(false);
    const [search, setSearch] = useState("");
    // 过滤走防抖，解包目录动辄上千个文件，每次按键都重算会卡手
    const debouncedSearch = useDebouncedValue(search);
    const [kindFilter, setKindFilter] = useState<string[]>([]);
    const [extFilter, setExtFilter] = useState<string[]>([]);
    const [selected, setSelected] = useState<Set<string>>(new Set());
    const [activePath, setActivePath] = useState<string>("");
    const [batchTarget, setBatchTarget] = useState<string>("json");
    const [converting, setConverting] = useState(false);
    const [outcomes, setOutcomes] = useState<ConvertOutcome[] | null>(null);
    const pendingFocusRef = useRef<string>("");
    const loadedDirRef = useRef<string>("");

    const load = useCallback(async () => {
        if (!unpackedDir) {
            loadedDirRef.current = "";
            setFiles([]);
            return;
        }
        setLoading(true);
        try {
            const result = await AbaExplorerService.ListUnpackedDir(unpackedDir);
            const loaded = result?.files ?? [];
            loadedDirRef.current = unpackedDir;
            setFiles(loaded);
            setSelected(new Set());
            const focusPath = pendingFocusRef.current;
            const matched = focusPath ? loaded.find((file) => sameFilePath(file.absPath, focusPath)) : undefined;
            pendingFocusRef.current = "";
            setActivePath(matched ? matched.absPath : "");
        } catch (error) {
            loadedDirRef.current = "";
            setFiles([]);
            message.error(describeError(error));
        } finally {
            setLoading(false);
        }
    }, [unpackedDir]);

    useEffect(() => {
        const focusPath = (location.state as { focusPath?: string } | null)?.focusPath;
        if (!focusPath) return;
        pendingFocusRef.current = focusPath;
        // 如果目录未变化，load 不会重新触发：文件已在列表里就直接选中，否则刷新一次以收纳刚放入的文件
        if (loadedDirRef.current === unpackedDir && unpackedDir) {
            const matched = files.find((file) => sameFilePath(file.absPath, focusPath));
            if (matched) {
                pendingFocusRef.current = "";
                setActivePath(matched.absPath);
            } else {
                void load();
            }
        }
        // 只响应新的路由跳转事件（例如再次拖入文件）
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [location.key]);

    useEffect(() => {
        void load();
    }, [load]);

    const chooseDir = useCallback(async () => {
        try {
            const dir = await AppService.SelectDirectory(t("UnpackedPage.choose_dir"));
            if (dir) setUnpackedDir(dir);
        } catch (error) {
            message.error(describeError(error));
        }
    }, [t]);

    // 本页的"打开"就是选一个解包目录
    useProvideOpenAction(t("UnpackedPage.choose_dir"), chooseDir);

    const kindOptions = useMemo(() => {
        const counts = new Map<string, number>();
        files.forEach((file) => {
            const key = file.kind || t("UnpackedPage.root");
            counts.set(key, (counts.get(key) ?? 0) + 1);
        });
        return [...counts.entries()]
            .sort((left, right) => right[1] - left[1])
            .map(([kind, count]) => ({value: kind, label: `${kind} (${count})`}));
    }, [files, t]);

    // 后缀名筛选按磁盘上的真实文件名取后缀，比 Unity 类型目录更细（.model / .mmesh / .menuassets…）
    // The extension filter reads the suffix from the real file name on disk, which is finer grained than the Unity type directory
    const extOptions = useMemo(() => {
        const counts = new Map<string, number>();
        files.forEach((file) => {
            const key = fileExtension(file.relPath) || t("Common.no_extension");
            counts.set(key, (counts.get(key) ?? 0) + 1);
        });
        return [...counts.entries()]
            .sort((left, right) => right[1] - left[1])
            .map(([ext, count]) => ({value: ext, label: `${ext} (${count})`}));
    }, [files, t]);

    const rows = useMemo(() => {
        const keyword = debouncedSearch.trim().toLowerCase();
        return files.filter((file) => {
            if (kindFilter.length > 0 && !kindFilter.includes(file.kind || t("UnpackedPage.root"))) return false;
            if (extFilter.length > 0
                && !extFilter.includes(fileExtension(file.relPath) || t("Common.no_extension"))) return false;
            if (!keyword) return true;
            return file.relPath.toLowerCase().includes(keyword);
        });
    }, [files, debouncedSearch, kindFilter, extFilter, t]);

    const activeFile = useMemo(
        () => files.find((file) => file.absPath === activePath) ?? null,
        [files, activePath]
    );

    const allVisibleSelected = rows.length > 0 && rows.every((file) => selected.has(file.absPath));

    const toggleAllVisible = () => {
        const next = new Set(selected);
        if (allVisibleSelected) {
            rows.forEach((file) => next.delete(file.absPath));
        } else {
            rows.forEach((file) => next.add(file.absPath));
        }
        setSelected(next);
    };

    const toggleOne = (absPath: string) => {
        const next = new Set(selected);
        if (next.has(absPath)) {
            next.delete(absPath);
        } else {
            next.add(absPath);
        }
        setSelected(next);
    };

    const convertSelected = async () => {
        if (selected.size === 0) return;
        setConverting(true);
        try {
            const outDir = await AppService.SelectDirectory(t("UnpackedPage.choose_output_dir"));
            if (!outDir) return;
            const result = await ConvertService.ConvertBatch([...selected], batchTarget, outDir);
            setOutcomes(result ?? []);
        } catch (error) {
            message.error(describeError(error));
        } finally {
            setConverting(false);
        }
    };

    const openPackPage = () => {
        setUnpackedDir(unpackedDir);
        navigate("/pack");
    };

    if (!unpackedDir) {
        return (
            <EmptyState
                description={t("UnpackedPage.no_dir")}
                hint={t("UnpackedPage.no_dir_hint")}
                actionLabel={t("UnpackedPage.choose_dir")}
                onAction={chooseDir}
            />
        );
    }

    const columns: VirtualColumn<UnpackedFile>[] = [
        {
            key: "select",
            title: <Checkbox checked={allVisibleSelected} onChange={toggleAllVisible}/>,
            width: "44px",
            align: "center",
            resizable: false,
            render: (row) => (
                <Checkbox
                    checked={selected.has(row.absPath)}
                    onChange={() => toggleOne(row.absPath)}
                    onClick={(event) => event.stopPropagation()}
                />
            ),
        },
        {
            key: "kind",
            title: t("UnpackedPage.kind"),
            width: "minmax(120px, 1fr)",
            sortValue: (row) => row.kind || "",
            render: (row) =>
                row.kind ? (
                    <Tag color={typeColor(row.kind)} style={{marginInlineEnd: 0}}>{row.kind}</Tag>
                ) : (
                    <Tag style={{marginInlineEnd: 0}}>{t("UnpackedPage.root")}</Tag>
                ),
        },
        {
            key: "name",
            title: t("UnpackedPage.file"),
            width: "minmax(200px, 3fr)",
            sortValue: (row) => baseName(row.relPath),
            render: (row) => baseName(row.relPath),
        },
        {
            key: "size",
            title: t("UnpackedPage.size"),
            width: "110px",
            align: "right",
            mono: true,
            sortValue: (row) => row.size,
            render: (row) => formatBytes(row.size),
        },
    ];

    return (
        <Card
            style={{flex: 1, minWidth: 0, display: "flex", flexDirection: "column"}}
            styles={{body: {flex: 1, minHeight: 0, display: "flex", flexDirection: "column", padding: 16}}}
        >
            <PathHeader
                path={unpackedDir}
                onReload={load}
                actions={
                    <Button icon={<InboxOutlined/>} onClick={openPackPage}>
                        {t("UnpackedPage.pack_this")}
                    </Button>
                }
            />

            <Space wrap style={{marginBottom: 12}}>
                <Input.Search
                    allowClear
                    placeholder={t("UnpackedPage.search_placeholder")}
                    style={{width: 260}}
                    value={search}
                    onChange={(event) => setSearch(event.target.value)}
                />
                <Select
                    allowClear
                    mode="multiple"
                    maxTagCount="responsive"
                    placeholder={t("UnpackedPage.filter_kind")}
                    style={{minWidth: 200}}
                    options={kindOptions}
                    value={kindFilter}
                    onChange={setKindFilter}
                />
                <Select
                    allowClear
                    mode="multiple"
                    maxTagCount="responsive"
                    placeholder={t("UnpackedPage.filter_ext")}
                    style={{minWidth: 180}}
                    options={extOptions}
                    value={extFilter}
                    onChange={setExtFilter}
                />
                {/* 转换目标挂在按钮上：主按钮按当前目标转换，右侧箭头换目标，筛选区只留筛选 */}
                {/* The conversion target lives on the button: the main half converts with the current target and the arrow switches it */}
                <Space.Compact>
                    <Button
                        type="primary"
                        icon={<SwapOutlined/>}
                        disabled={selected.size === 0}
                        loading={converting}
                        onClick={() => void convertSelected()}
                    >
                        {t("UnpackedPage.convert_selected", {count: selected.size})}
                    </Button>
                    <Tooltip title={t("UnpackedPage.choose_target")}>
                        <Dropdown
                            trigger={["click"]}
                            disabled={selected.size === 0}
                            menu={{
                                items: TargetOrder.map((key) => ({key, label: t(`Target.${key}`)})),
                                selectable: true,
                                selectedKeys: [batchTarget],
                                onClick: ({key}) => setBatchTarget(key),
                            }}
                        >
                            <Button type="primary" disabled={selected.size === 0}>
                                {t(`Target.${batchTarget}`)} <DownOutlined/>
                            </Button>
                        </Dropdown>
                    </Tooltip>
                </Space.Compact>
                <Text type="secondary">
                    {t("UnpackedPage.count", {shown: rows.length, total: files.length})}
                </Text>
                <Text type="secondary" style={{fontSize: 12}}>
                    {t("ModEditor.double_click_hint")}
                </Text>
            </Space>

            {loading && files.length === 0 ? (
                <Skeleton active paragraph={{rows: 8}}/>
            ) : (
                <Splitter style={{flex: 1, minHeight: 0}}>
                    <Splitter.Panel defaultSize="58%" min="30%">
                        <VirtualTable
                            rows={rows}
                            columns={columns}
                            rowKey={(row) => row.absPath}
                            defaultSort={{key: "name", order: "asc"}}
                            widthStorageKey={UnpackedFileTableWidthsKey}
                            selectedKey={activePath}
                            onRowClick={(row) => setActivePath(row.absPath)}
                            onRowDoubleClick={(row) => void openInModEditor(row.absPath)}
                            emptyText={t("UnpackedPage.empty")}
                        />
                    </Splitter.Panel>
                    <Splitter.Panel min="25%">
                        <FilePreviewPanel file={activeFile}/>
                    </Splitter.Panel>
                </Splitter>
            )}

            <Modal
                open={outcomes !== null}
                title={t("UnpackedPage.batch_result")}
                width={760}
                footer={<Button type="primary" onClick={() => setOutcomes(null)}>{t("Common.close")}</Button>}
                onCancel={() => setOutcomes(null)}
            >
                <Text type="secondary" style={{display: "block", marginBottom: 8}}>
                    {t("UnpackedPage.batch_summary", {
                        ok: formatNumber((outcomes ?? []).filter((item) => !item.error).length),
                        failed: formatNumber((outcomes ?? []).filter((item) => item.error).length),
                    })}
                </Text>
                <Table
                    size="small"
                    pagination={{pageSize: 10, hideOnSinglePage: true}}
                    rowKey={(row) => row.inputPath}
                    dataSource={outcomes ?? []}
                    columns={[
                        {
                            title: t("UnpackedPage.result_file"),
                            dataIndex: "inputPath",
                            render: (value: string) => baseName(value),
                        },
                        {
                            title: t("UnpackedPage.result_status"),
                            key: "status",
                            width: 110,
                            render: (_, row) =>
                                row.error ? (
                                    <Tag color="red" style={{marginInlineEnd: 0}}>{t("UnpackedPage.failed")}</Tag>
                                ) : (
                                    <Tag color="green" style={{marginInlineEnd: 0}}>{t("UnpackedPage.ok")}</Tag>
                                ),
                        },
                        {
                            title: t("UnpackedPage.result_detail"),
                            key: "detail",
                            render: (_, row) =>
                                row.error ? (
                                    <Text type="danger" style={{fontSize: 12}}>{row.error}</Text>
                                ) : row.target === "model" ? (
                                    <Text type="secondary" style={{fontSize: 12}}>
                                        {t("UnpackedPage.model_output_detail", {dir: baseName(row.outputPath) || row.outputPath})}
                                    </Text>
                                ) : (
                                    <Text type="secondary" style={{fontSize: 12}}>{baseName(row.outputPath)}</Text>
                                ),
                        },
                    ]}
                />
            </Modal>
        </Card>
    );
};

export default UnpackedPage;
