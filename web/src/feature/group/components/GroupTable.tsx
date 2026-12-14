// src/feature/group/components/GroupTable.tsx
import { useState, useRef, useCallback, useMemo } from 'react'
import {
    useReactTable,
    getCoreRowModel,
    ColumnDef,
} from '@tanstack/react-table'
import { useGroups, useUpdateGroupStatus } from '../hooks'
import type { Group } from '@/types/group'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import {
    MoreHorizontal, Plus, Trash2, RefreshCcw, Pencil,
    PowerOff, Power, Key, Search
} from 'lucide-react'
import {
    DropdownMenu, DropdownMenuContent,
    DropdownMenuItem, DropdownMenuTrigger
} from '@/components/ui/dropdown-menu'
import { DataTable } from '@/components/table/motion-data-table'
import { ServerPagination } from '@/components/table/server-pagination'
import { DeleteGroupDialog } from './DeleteGroupDialog'
import { GroupDialog } from './GroupDialog'
import { CreateGroupDialog } from './CreateGroupDialog'
import { CreateGroupTokenDialog } from './CreateGroupTokenDialog'
import { useTranslation } from 'react-i18next'
import { AnimatedIcon } from '@/components/ui/animation/components/animated-icon'
import { AnimatedButton } from '@/components/ui/animation/components/animated-button'
import { Badge } from '@/components/ui/badge'
import { StatusBadge } from '@/components/common/StatusBadge'
import { DisableReasonDialog } from '@/components/common/DisableReasonDialog'
import { format } from 'date-fns'
import { useGroupSummaryMetrics } from '@/feature/monitor/runtime-hooks'

// Format currency amount
const formatAmount = (amount: number): string => {
    if (amount >= 1000000) {
        return `${(amount / 1000000).toFixed(2)}M`
    }
    if (amount >= 1000) {
        return `${(amount / 1000).toFixed(2)}K`
    }
    return amount.toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 6 })
}

// Format timestamp to date string
const formatTimestamp = (timestamp: number): string => {
    if (!timestamp) return '-'
    return format(new Date(timestamp), 'yyyy-MM-dd HH:mm')
}

const formatAccessedAt = (timestamp: number, neverLabel: string): string => {
    if (!timestamp || timestamp <= 0) return neverLabel
    return format(new Date(timestamp), 'yyyy-MM-dd HH:mm')
}

export function GroupTable() {
    const { t } = useTranslation()

    // State management
    const [groupDialogOpen, setGroupDialogOpen] = useState(false)
    const [createGroupDialogOpen, setCreateGroupDialogOpen] = useState(false)
    const [deleteDialogOpen, setDeleteDialogOpen] = useState(false)
    const [tokenDialogOpen, setTokenDialogOpen] = useState(false)
    const [selectedGroupId, setSelectedGroupId] = useState<string | null>(null)
    const [editingGroup, setEditingGroup] = useState<Group | null>(null)
    const [groupToDisable, setGroupToDisable] = useState<Group | null>(null)
    const [isDisabling, setIsDisabling] = useState(false)
    const [isRefreshAnimating, setIsRefreshAnimating] = useState(false)
    const [searchInput, setSearchInput] = useState('')
    const [searchKeyword, setSearchKeyword] = useState<string | undefined>(undefined)
    const searchTimerRef = useRef<ReturnType<typeof setTimeout>>(null)
    const [page, setPage] = useState(1)
    const [pageSize, setPageSize] = useState(20)

    const handleSearchChange = useCallback((value: string) => {
        setSearchInput(value)
        if (searchTimerRef.current) clearTimeout(searchTimerRef.current)
        searchTimerRef.current = setTimeout(() => {
            setSearchKeyword(value || undefined)
            setPage(1)
        }, 300)
    }, [])

    // Get groups list
    const {
        data,
        isLoading,
        refetch
    } = useGroups(page, pageSize, searchKeyword)

    // Update group status
    const { updateStatus, isLoading: isStatusUpdating } = useUpdateGroupStatus()

    const groups = useMemo(() => data?.groups || [], [data?.groups])
    const { data: runtimeMetrics } = useGroupSummaryMetrics(
        {
            groups: groups.map((group) => group.id),
        },
        groups.length > 0,
    )
    // Open create group dialog
    const openCreateDialog = () => {
        setGroupDialogOpen(false)
        setEditingGroup(null)
        setCreateGroupDialogOpen(true)
    }

    const openEditDialog = (group: Group) => {
        setGroupDialogOpen(false)
        setEditingGroup(group)
        setCreateGroupDialogOpen(true)
    }

    // Open group detail dialog
    const openDetailDialog = (groupId: string) => {
        setSelectedGroupId(groupId)
        setGroupDialogOpen(true)
    }

    // Open delete dialog
    const openDeleteDialog = (groupId: string) => {
        setGroupDialogOpen(false)
        setSelectedGroupId(groupId)
        setDeleteDialogOpen(true)
    }

    // Open token creation dialog
    const openTokenDialog = (groupId: string) => {
        setGroupDialogOpen(false)
        setSelectedGroupId(groupId)
        setTokenDialogOpen(true)
    }

    // Enabling takes effect at once, disabling asks for a reason first
    const handleStatusChange = (group: Group) => {
        if (group.status === 2) {
            updateStatus({ groupId: group.id, status: { status: 1 } })
            return
        }
        setGroupToDisable(group)
    }

    const disableGroup = (reason: string) => {
        if (!groupToDisable) return
        setIsDisabling(true)
        updateStatus(
            { groupId: groupToDisable.id, status: { status: 2, ban_reason: reason || undefined } },
            {
                onSuccess: () => setGroupToDisable(null),
                onSettled: () => setIsDisabling(false),
            },
        )
    }

    // Refresh groups list
    const refreshGroups = () => {
        setIsRefreshAnimating(true)
        refetch()
        setTimeout(() => {
            setIsRefreshAnimating(false)
        }, 1000)
    }

    // Table column definitions

    const columns: ColumnDef<Group>[] = useMemo(() => [
        {
            accessorKey: 'id',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("group.name")}</div>,
            cell: ({ row }) => (
                <div className="font-medium">
                    {row.original.id}
                </div>
            ),
        },
        {
            accessorKey: 'status',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("group.status")}</div>,
            cell: ({ row }) => (
                <StatusBadge enabled={row.original.status !== 2} label={t(row.original.status === 2 ? "group.disabled" : "group.enabled")} reason={row.original.ban_reason} />
            ),
        },
        {
            accessorKey: 'available_sets',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("group.availableSets")}</div>,
            cell: ({ row }) => {
                const availableSets = row.original.available_sets || []
                return (
                    <button
                        type="button"
                        className="flex max-w-[280px] flex-wrap gap-1 text-left"
                        onClick={(e) => {
                            e.stopPropagation()
                            openEditDialog(row.original)
                        }}
                    >
                        {availableSets.length === 0 ? (
                            <Badge variant="secondary" className="cursor-pointer">
                                default
                            </Badge>
                        ) : (
                            availableSets.map((item) => (
                                <Badge
                                    key={`${row.original.id}-${item}`}
                                    variant="secondary"
                                    className="max-w-full cursor-pointer break-all"
                                >
                                    {item}
                                </Badge>
                            ))
                        )}
                    </button>
                )
            },
        },
        {
            accessorKey: 'request_count',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("group.requestCount")}</div>,
            cell: ({ row }) => (
                <div className="font-mono">
                    {row.original.request_count?.toLocaleString() || 0}
                </div>
            ),
        },
        {
            id: 'runtime',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("common.runtime")}</div>,
            cell: ({ row }) => {
                const metric = runtimeMetrics?.groups?.[row.original.id]
                if (!metric) {
                    return <div className="text-muted-foreground text-sm">-</div>
                }
                return (
                    <div className="flex flex-wrap gap-1">
                        <Badge variant="outline" className="text-xs">RPM {metric.rpm.toLocaleString()}</Badge>
                        <Badge variant="outline" className="text-xs">TPM {metric.tpm.toLocaleString()}</Badge>
                    </div>
                )
            },
        },
        {
            accessorKey: 'used_amount',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("group.usedAmount")}</div>,
            cell: ({ row }) => (
                <div className="font-mono">
                    ${formatAmount(row.original.used_amount || 0)}
                </div>
            ),
        },
        {
            accessorKey: 'created_at',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("group.createdAt")}</div>,
            cell: ({ row }) => (
                <div className="text-sm text-muted-foreground">
                    {formatTimestamp(row.original.created_at)}
                </div>
            ),
        },
        {
            accessorKey: 'accessed_at',
            header: () => <div className="font-medium py-3.5 whitespace-nowrap">{t("group.accessedAt")}</div>,
            cell: ({ row }) => (
                <div className="text-sm text-muted-foreground">
                    {formatAccessedAt(row.original.accessed_at, t("token.never"))}
                </div>
            ),
        },
        {
            id: 'actions',
            cell: ({ row }) => (
                <div onClick={(e) => e.stopPropagation()}>
                    <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                            <Button variant="ghost" size="icon" aria-label={t("ui.actions")}>
                                <MoreHorizontal className="h-4 w-4" />
                            </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                            <DropdownMenuItem
                                onClick={() => openEditDialog(row.original)}
                            >
                                <Pencil className="mr-2 h-4 w-4" />
                                {t("group.edit")}
                            </DropdownMenuItem>
                            <DropdownMenuItem
                                onClick={() => openTokenDialog(row.original.id)}
                            >
                                <Key className="mr-2 h-4 w-4" />
                                {t("group.createKey")}
                            </DropdownMenuItem>
                            <DropdownMenuItem
                                onSelect={() => handleStatusChange(row.original)}
                                disabled={isStatusUpdating}
                            >
                                {row.original.status === 2 ? (
                                    <>
                                        <Power className="mr-2 h-4 w-4 text-emerald-600 dark:text-emerald-500" />
                                        {t("group.enable")}
                                    </>
                                ) : (
                                    <>
                                        <PowerOff className="mr-2 h-4 w-4 text-yellow-600 dark:text-yellow-500" />
                                        {t("group.disable")}
                                    </>
                                )}
                            </DropdownMenuItem>
                            <DropdownMenuItem
                                onClick={() => openDeleteDialog(row.original.id)}
                                className="text-destructive"
                            >
                                <Trash2 className="mr-2 h-4 w-4" />
                                {t("group.delete")}
                            </DropdownMenuItem>
                        </DropdownMenuContent>
                    </DropdownMenu>
                </div>
            ),
        },
    ], [t, isStatusUpdating, runtimeMetrics])

    // Initialize table
    const table = useReactTable({
        data: groups,
        columns,
        getCoreRowModel: getCoreRowModel(),
        manualPagination: true,
    })

    return (
        <div className="h-full flex flex-col min-h-0">
            <section className="resource-page">
                {/* Title and action buttons */}
                <div className="contents">
                <div className="resource-header">
                    <h2 className="text-lg font-semibold text-foreground">
                        {t("group.management")}
                    </h2>
                    <div className="resource-actions">
                        <div className="relative">
                            <Search className="absolute left-2.5 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
                            <Input
                                placeholder={t("common.search")}
                                value={searchInput}
                                onChange={(e) => handleSearchChange(e.target.value)}
                                className="h-9 w-full pl-8 sm:w-56"
                            />
                        </div>
                        <AnimatedButton>
                            <Button
                                variant="outline"
                                size="sm"
                                onClick={refreshGroups}
                                className="flex items-center gap-2 justify-center"
                            >
                                <AnimatedIcon animationVariant="continuous-spin" isAnimating={isRefreshAnimating} className="h-4 w-4">
                                    <RefreshCcw className="h-4 w-4" />
                                </AnimatedIcon>
                                {t("group.refresh")}
                            </Button>
                        </AnimatedButton>
                        <AnimatedButton>
                            <Button
                                size="sm"
                                onClick={openCreateDialog}
                                className="flex items-center gap-1 bg-primary hover:bg-primary/90"
                            >
                                <Plus className="h-3.5 w-3.5" />
                                {t("group.add")}
                            </Button>
                        </AnimatedButton>
                    </div>
                </div>
                </div>

                {/* Table container */}
                <div className="resource-table">
                    <div className="resource-table-body">
                        <DataTable
                            table={table}
                            loadingStyle="skeleton"
                            columns={columns}
                            isLoading={isLoading}
                            fixedHeader={true}
                            animatedRows={true}
                            showScrollShadows={true}
                            onRowClick={(group) => openDetailDialog(group.id)}
                        />
                    </div>

                    {/* Pagination */}
                    <ServerPagination
                        page={page}
                        pageSize={pageSize}
                        total={data?.total}
                        onPageChange={setPage}
                        onPageSizeChange={(size) => { setPageSize(size); setPage(1) }}
                    />
                </div>
            </section>

            {/* Group detail dialog */}
            <GroupDialog
                open={groupDialogOpen}
                onOpenChange={setGroupDialogOpen}
                groupId={selectedGroupId}
            />

            {/* Create group dialog */}
            <CreateGroupDialog
                open={createGroupDialogOpen}
                onOpenChange={setCreateGroupDialogOpen}
                group={editingGroup}
            />

            {/* Delete group dialog */}
            <DeleteGroupDialog
                open={deleteDialogOpen}
                onOpenChange={setDeleteDialogOpen}
                groupId={selectedGroupId}
                onDeleted={() => setSelectedGroupId(null)}
            />

            {/* Create token dialog */}
            <CreateGroupTokenDialog
                open={tokenDialogOpen}
                onOpenChange={setTokenDialogOpen}
                groupId={selectedGroupId}
                onCreated={() => setSelectedGroupId(null)}
            />

            {/* Disable reason dialog */}
            {groupToDisable && (
                <DisableReasonDialog
                    key={`disable-${groupToDisable.id}`}
                    title={t('group.disableTitle', { name: groupToDisable.id })}
                    confirmText={t('group.disable')}
                    submitting={isDisabling}
                    onSubmit={disableGroup}
                    onClose={() => setGroupToDisable(null)}
                />
            )}
        </div>
    )
}
