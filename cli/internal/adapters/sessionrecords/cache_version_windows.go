package sessionrecords

// windowsRecordCaches sets the cache versions of Windows apart from those of
// Unix. Version 3 on Windows was the preview whose entries hold folders as
// the tools wrote them; from 1003 on they hold platform.FolderKey's form.
const windowsRecordCaches = 1000
