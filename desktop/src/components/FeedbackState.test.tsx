import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import { FeedbackState, InlineError, LoadingState } from './FeedbackState'

describe('FeedbackState', () => {
  it('renders one consistent structure for empty, loading, and error feedback', () => {
    const empty = renderToStaticMarkup(
      <FeedbackState icon="workspace" title="No projects" description="Open a repository to begin." />,
    )
    expect(empty).toContain('class="feedback-state"')
    expect(empty).toContain('No projects')
    expect(empty).toContain('Open a repository to begin.')

    const loading = renderToStaticMarkup(<LoadingState label="Loading workspace" rows={3} panel />)
    expect(loading).toContain('feedback-loading is-panel')
    expect(loading).toContain('aria-busy="true"')
    expect((loading.match(/class="feedback-skeleton"/g) || []).length).toBe(1)

    const error = renderToStaticMarkup(
      <FeedbackState error title="Connection failed" description="Check the Hub address." />,
    )
    expect(error).toContain('is-error')
    expect(error).toContain('role="alert"')

    const inline = renderToStaticMarkup(<InlineError message="Retry failed" onRetry={() => undefined} />)
    expect(inline).toContain('feedback-inline-error')
    expect(inline).toContain('Retry failed')
  })
})
