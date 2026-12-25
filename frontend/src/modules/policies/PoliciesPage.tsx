import { useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Cpu, FolderCog, Play, Sliders } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { PageHeader, Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/controls'
import { useAuthCapabilities } from '@/lib/useAuthCapabilities'
import { getMessages } from '@/locales'
import { useUIStore } from '@/stores/uiStore'
import { GlobalPolicyTab } from './GlobalPolicyTab'
import { parsePoliciesTab } from './policyHelpers'
import { PolicySimulatorDialog } from './PolicySimulatorDialog'
import { RepoOverridesTab } from './RepoOverridesTab'
import { RunnerPoolsTab } from './RunnerPoolsTab'

export function PoliciesPage() {
  const { locale } = useUIStore()
  const t = getMessages(locale)
  const { can } = useAuthCapabilities()
  const canWritePolicies = can('policies.write')
  const [searchParams, setSearchParams] = useSearchParams()
  const [simulatorOpen, setSimulatorOpen] = useState(false)
  const activeTab = parsePoliciesTab(searchParams.get('tab'))

  function handleTabChange(nextTab: string) {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev)
        if (nextTab === 'global') next.delete('tab')
        else next.set('tab', nextTab)
        return next
      },
      { replace: true },
    )
  }

  return (
    <div className="min-w-0 space-y-4 sm:space-y-6">
      <PageHeader
        title={t.policies.title}
        description={t.policies.subtitle}
        actions={
          <Button
            type="button"
            variant="outline"
            size="sm"
            data-testid="open-policy-simulator-btn"
            onClick={() => setSimulatorOpen(true)}
          >
            <Play className="h-3.5 w-3.5" />
            <span>{t.policies.simulateBtn}</span>
          </Button>
        }
      />

      <Tabs value={activeTab} onValueChange={handleTabChange} className="space-y-4 sm:space-y-5">
        <TabsList>
          <TabsTrigger value="global">
            <Sliders className="h-4 w-4" />
            <span>{t.policies.globalTab}</span>
          </TabsTrigger>
          <TabsTrigger value="pools">
            <Cpu className="h-4 w-4" />
            <span>{t.policies.poolsTab}</span>
          </TabsTrigger>
          <TabsTrigger value="repos">
            <FolderCog className="h-4 w-4" />
            <span>{t.policies.reposTab}</span>
          </TabsTrigger>
        </TabsList>

        <TabsContent value="global">
          <GlobalPolicyTab canWritePolicies={canWritePolicies} />
        </TabsContent>

        <TabsContent value="pools">
          <RunnerPoolsTab canWritePolicies={canWritePolicies} />
        </TabsContent>

        <TabsContent value="repos">
          <RepoOverridesTab canWritePolicies={canWritePolicies} />
        </TabsContent>
      </Tabs>

      <PolicySimulatorDialog open={simulatorOpen} onOpenChange={setSimulatorOpen} />
    </div>
  )
}
