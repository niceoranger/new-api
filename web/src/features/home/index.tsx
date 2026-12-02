/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useCallback, useEffect, useMemo, useRef } from 'react'
import { useTranslation } from 'react-i18next'

import { PublicLayout } from '@/components/layout'
import {
  Footer,
  type FooterColumnProps,
} from '@/components/layout/components/footer'
import { RichContent } from '@/components/rich-content'
import { useTheme } from '@/context/theme-provider'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { isLikelyHtml } from '@/lib/content-format'
import { useAuthStore } from '@/stores/auth-store'

import {
  Closing,
  FAQ,
  Hero,
  Observatory,
  Pricing,
  ProviderBand,
  Services,
  Why,
} from './components'
import { DEFAULT_DOCS_URL } from './constants'
import { useHomePageContent } from './hooks'

export function Home() {
  const { i18n, t } = useTranslation()
  const iframeRef = useRef<HTMLIFrameElement>(null)
  const { resolvedTheme } = useTheme()
  const { auth } = useAuthStore()
  const isAuthenticated = !!auth.user
  const { content, isLoaded, isUrl } = useHomePageContent()
  const { status } = useStatus()
  const docsUrl = (status?.docs_link as string | undefined) || DEFAULT_DOCS_URL

  // Link text is passed as the i18n key; the shared Footer translates it
  const footerColumns = useMemo<FooterColumnProps[]>(
    () => [
      {
        title: 'home.footer.product',
        links: [
          { text: 'home.footer.models', href: '/pricing' },
          { text: 'home.footer.plans', href: '#pricing' },
          { text: 'home.footer.integration', href: '#integration' },
        ],
      },
      {
        title: 'home.footer.support',
        links: [
          { text: 'home.footer.faq', href: '#faq' },
          { text: 'home.footer.contact', href: '/about' },
          { text: 'home.footer.guide', href: docsUrl },
        ],
      },
      {
        title: 'home.footer.about',
        links: [
          { text: 'home.footer.aboutUs', href: '/about' },
          ...(status?.user_agreement_enabled
            ? [{ text: 'User Agreement', href: '/user-agreement' }]
            : []),
          ...(status?.privacy_policy_enabled
            ? [{ text: 'Privacy Policy', href: '/privacy-policy' }]
            : []),
          ...(status?.refund_policy_enabled
            ? [{ text: 'Refund Policy', href: '/refund-policy' }]
            : []),
        ],
      },
    ],
    [
      docsUrl,
      status?.user_agreement_enabled,
      status?.privacy_policy_enabled,
      status?.refund_policy_enabled,
    ]
  )

  const syncIframePreferences = useCallback(() => {
    try {
      iframeRef.current?.contentWindow?.postMessage(
        { themeMode: resolvedTheme },
        '*'
      )
      iframeRef.current?.contentWindow?.postMessage(
        { lang: i18n.language },
        '*'
      )
    } catch {
      // Cross-origin frames may reject access while navigating.
    }
  }, [i18n.language, resolvedTheme])

  useEffect(() => {
    if (isUrl) {
      syncIframePreferences()
    }
  }, [isUrl, syncIframePreferences])

  if (!isLoaded) {
    return (
      <PublicLayout showMainContainer={false}>
        <main className='flex min-h-screen items-center justify-center'>
          <div className='text-muted-foreground'>{t('Loading...')}</div>
        </main>
      </PublicLayout>
    )
  }

  if (content) {
    if (isUrl) {
      return (
        <PublicLayout showMainContainer={false}>
          {/*
            allow-top-navigation-by-user-activation: the custom home page URL is
            admin-configured (trusted); this lets its target="_top" nav/menu links
            navigate the top-level window on user click. The default sandbox blocks
            this on desktop, while some mobile browsers allow it via allow-popups,
            causing inconsistent behavior. This token only permits user-activated
            top-level navigation and does NOT grant same-origin access.
          */}
          <iframe
            ref={iframeRef}
            src={content}
            className='h-screen w-full border-none'
            title={t('Custom Home Page')}
            sandbox='allow-forms allow-popups allow-popups-to-escape-sandbox allow-scripts allow-top-navigation-by-user-activation'
            onLoad={syncIframePreferences}
          />
        </PublicLayout>
      )
    }

    const contentIsHtml = isLikelyHtml(content)

    if (contentIsHtml) {
      return (
        <PublicLayout showMainContainer={false}>
          <RichContent
            mode='html'
            htmlVariant='isolated'
            content={content}
            className='custom-home-content'
          />
        </PublicLayout>
      )
    }

    return (
      <PublicLayout>
        <div className='mx-auto max-w-6xl px-4 py-8'>
          <RichContent
            mode='markdown'
            content={content}
            className='custom-home-content'
          />
        </div>
      </PublicLayout>
    )
  }

  return (
    <PublicLayout showMainContainer={false} showFooter={false}>
      <HomeSections isAuthenticated={isAuthenticated} />
      <Footer columns={footerColumns} />
    </PublicLayout>
  )
}

interface HomeSectionsProps {
  isAuthenticated?: boolean
}

/** Default landing page: the branded section stack, without the shared layout */
export function HomeSections(props: HomeSectionsProps) {
  const { systemName, logo } = useSystemConfig()

  return (
    <main id='main'>
      <Hero
        isAuthenticated={props.isAuthenticated}
        systemName={systemName}
        logo={logo}
      />
      <ProviderBand />
      <Observatory />
      <Why systemName={systemName} />
      <Services />
      <Pricing />
      <FAQ />
      <Closing
        isAuthenticated={props.isAuthenticated}
        systemName={systemName}
        logo={logo}
      />
    </main>
  )
}
