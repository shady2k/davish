type UploadUpdate = { accepted: number } | { done: true } | { error: unknown }

export function uploadPanelFile(
  path: string,
  file: File,
  signal: AbortSignal,
  progress: (accepted: number) => void,
): Promise<void> {
  return new Promise((resolve, reject) => {
    const request = new XMLHttpRequest()
    let read = 0
    let done = false
    let accepted = 0

    function abort() {
      request.abort()
    }

    function receive() {
      const response = request.responseText
      for (
        let newline = response.indexOf('\n', read);
        newline !== -1;
        newline = response.indexOf('\n', read)
      ) {
        const update = JSON.parse(response.slice(read, newline)) as UploadUpdate
        read = newline + 1
        if ('error' in update) throw update.error
        if ('done' in update && update.done === true && accepted === file.size) done = true
        if (
          'accepted' in update &&
          Number.isSafeInteger(update.accepted) &&
          update.accepted > accepted &&
          update.accepted <= file.size
        ) {
          accepted = update.accepted
          progress(accepted)
        }
      }
    }

    if (signal.aborted) {
      reject(signal.reason)
      return
    }

    request.open('POST', './api/bindings/FilesUpload')
    request.onprogress = () => {
      if (request.status !== 200) return
      try {
        receive()
      } catch (error) {
        reject(error)
        abort()
      }
    }
    request.onload = () => {
      try {
        if (request.status !== 200) throw JSON.parse(request.responseText)
        receive()
        if (!done) throw { code: 'CONN_UNREACHABLE' }
        resolve()
      } catch (error) {
        reject(error)
      }
    }
    request.onerror = () => reject({ code: 'CONN_UNREACHABLE' })
    request.onabort = () => reject(signal.reason)
    request.onloadend = () => signal.removeEventListener('abort', abort)
    signal.addEventListener('abort', abort, { once: true })
    const multipart = new FormData()
    multipart.set('path', path)
    multipart.set('size', String(file.size))
    multipart.set('file', file)
    request.send(multipart)
  })
}
