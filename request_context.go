package httpdispatcher

import (
	"context"
)

func (c *Context) ensureRequestContext() Header {
	if c == nil || c.Request == nil {
		return Header{}
	}

	header := c.normalizeRequestHeader()
	reqCtx := c.bindRequestContext(header)
	c.Request = c.Request.WithContext(reqCtx)
	c.InputHeaders = header
	return header
}

func (c *Context) normalizeRequestHeader() Header {
	existingHeader := headerFromContext(c.Request.Context())
	header := parseHttpHeaders(c.Request.Header, c.Request)
	if header.TraceID() == "" {
		if existingHeader.TraceID() != "" {
			header.setTraceID(existingHeader.TraceID())
		} else {
			header.setTraceID(hostFns.NewTraceID())
		}
	}
	if header.RequestID() == "" {
		header.setRequestID(existingHeader.RequestID())
	}
	if header.SessionID() == "" {
		if existingHeader.SessionID() != "" {
			header.setSessionID(existingHeader.SessionID())
		} else {
			header.setSessionID(hostFns.NewSessionID())
		}
	}
	return header
}

func (c *Context) bindRequestContext(header Header) context.Context {
	reqCtx := c.Request.Context()
	reqCtx = hostFns.BindTrace(reqCtx, header.TraceID())
	reqCtx = bindHeader(reqCtx, header)
	reqCtx = CtxBindContext(reqCtx, c)
	reqCtx = bindCaller(reqCtx, c)
	return reqCtx
}
