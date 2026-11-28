# generated — do not edit · tools-hash 0123abcd · generator test-1
"""MCP server everything: generated bindings, one function per tool."""
from __future__ import annotations

from typing import Any, Dict, List, Literal, Optional, TypedDict, Union, cast

from dun_mcp._runtime import McpError, Result, call_tool  # noqa: F401

SERVER = "everything"
TOOLS_HASH = "0123abcd"


def echo(*, message: str) -> Result:
    """Echo Tool
    
    Echoes back the input string
    
    Args:
        message: Message to echo
    """
    _args: Dict[str, Any] = {"message": message}
    return cast(Result, call_tool(SERVER, "echo", _args, TOOLS_HASH))


def get_annotated_message(*, messageType: Literal["error", "success", "debug"], includeImage: Optional[bool] = None) -> Result:
    """Get Annotated Message Tool
    
    Demonstrates how annotations can be used to provide metadata about content.
    
    Args:
        includeImage: Whether to include an example image (optional; default false)
        messageType: Type of message to demonstrate different annotation patterns
    """
    _args: Dict[str, Any] = {"messageType": messageType}
    if includeImage is not None:
        _args["includeImage"] = includeImage
    return cast(Result, call_tool(SERVER, "get-annotated-message", _args, TOOLS_HASH))


def get_env(**extra: Any) -> Result:
    """Print Environment Tool
    
    Returns all environment variables, helpful for debugging MCP server configuration
    
    Args:
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "get-env", _args, TOOLS_HASH))


def get_resource_links(*, count: Optional[float] = None) -> Result:
    """Get Resource Links Tool
    
    Returns up to ten resource links that reference different types of resources
    
    Args:
        count: Number of resource links to return (1-10) (optional; default 3)
    """
    _args: Dict[str, Any] = {}
    if count is not None:
        _args["count"] = count
    return cast(Result, call_tool(SERVER, "get-resource-links", _args, TOOLS_HASH))


def get_resource_reference(*, resourceId: Optional[float] = None, resourceType: Optional[Literal["Text", "Blob"]] = None) -> Result:
    """Get Resource Reference Tool
    
    Returns a resource reference that can be used by MCP clients
    
    Args:
        resourceId: ID of the text resource to fetch (optional; default 1)
        resourceType: (optional; default \"Text\")
    """
    _args: Dict[str, Any] = {}
    if resourceId is not None:
        _args["resourceId"] = resourceId
    if resourceType is not None:
        _args["resourceType"] = resourceType
    return cast(Result, call_tool(SERVER, "get-resource-reference", _args, TOOLS_HASH))


GetStructuredContentOutput = TypedDict("GetStructuredContentOutput", {
    "conditions": "str",
    "humidity": "float",
    "temperature": "float",
})


def get_structured_content(*, location: Literal["New York", "Chicago", "Los Angeles"]) -> GetStructuredContentOutput:
    """Get Structured Content Tool
    
    Returns structured content along with an output schema for client data validation
    
    Args:
        location: Choose city
    """
    _args: Dict[str, Any] = {"location": location}
    return cast("GetStructuredContentOutput", call_tool(SERVER, "get-structured-content", _args, TOOLS_HASH))


def get_sum(*, a: float, b: float) -> Result:
    """Get Sum Tool
    
    Returns the sum of two numbers
    
    Args:
        a: First number
        b: Second number
    """
    _args: Dict[str, Any] = {"a": a, "b": b}
    return cast(Result, call_tool(SERVER, "get-sum", _args, TOOLS_HASH))


def get_tiny_image(**extra: Any) -> Result:
    """Get Tiny Image Tool
    
    Returns a tiny MCP logo image.
    
    Args:
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "get-tiny-image", _args, TOOLS_HASH))


def gzip_file_as_resource(*, data: Optional[str] = None, name: Optional[str] = None, outputType: Optional[Literal["resourceLink", "resource"]] = None) -> Result:
    """GZip File as Resource Tool
    
    Compresses a single file using gzip compression. Depending upon the selected output type, returns either the compressed data as a gzipped resource or a resource link, allowing it to be downloaded in a subsequent request during the current session.
    
    Args:
        data: URL or data URI of the file content to compress (optional; default \"https://raw.githubusercontent.com/modelcontextprotocol/servers/refs/heads/main/README.md\")
        name: Name of the output file (optional; default \"README.md.gz\")
        outputType: How the resulting gzipped file should be returned. 'resourceLink' returns a link to a resource that can be read later, 'resource' returns a full resource object. (optional; default \"resourceLink\")
    """
    _args: Dict[str, Any] = {}
    if data is not None:
        _args["data"] = data
    if name is not None:
        _args["name"] = name
    if outputType is not None:
        _args["outputType"] = outputType
    return cast(Result, call_tool(SERVER, "gzip-file-as-resource", _args, TOOLS_HASH))


def toggle_simulated_logging(**extra: Any) -> Result:
    """Toggle Simulated Logging
    
    Toggles simulated, random-leveled logging on or off.
    
    Args:
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "toggle-simulated-logging", _args, TOOLS_HASH))


def toggle_subscriber_updates(**extra: Any) -> Result:
    """Toggle Subscriber Updates
    
    Toggles simulated resource subscription updates on or off.
    
    Args:
        extra: further arguments, sent as given.
    """
    _args: Dict[str, Any] = {}
    _args.update(extra)
    return cast(Result, call_tool(SERVER, "toggle-subscriber-updates", _args, TOOLS_HASH))


def trigger_long_running_operation(*, duration: Optional[float] = None, steps: Optional[float] = None) -> Result:
    """Trigger Long Running Operation Tool
    
    Demonstrates a long running operation with progress updates.
    
    Args:
        duration: Duration of the operation in seconds (optional; default 10)
        steps: Number of steps in the operation (optional; default 5)
    """
    _args: Dict[str, Any] = {}
    if duration is not None:
        _args["duration"] = duration
    if steps is not None:
        _args["steps"] = steps
    return cast(Result, call_tool(SERVER, "trigger-long-running-operation", _args, TOOLS_HASH))


def simulate_research_query(*, topic: str, ambiguous: Optional[bool] = None) -> Result:
    """Simulate Research Query
    
    Simulates a deep research operation that gathers, analyzes, and synthesizes information. Demonstrates MCP task-based operations with progress through multiple stages. If 'ambiguous' is true and client supports elicitation, sends an elicitation request for clarification.
    
    Args:
        ambiguous: Simulate an ambiguous query that requires clarification (triggers input_required status) (optional; default false)
        topic: The research topic to investigate
    """
    _args: Dict[str, Any] = {"topic": topic}
    if ambiguous is not None:
        _args["ambiguous"] = ambiguous
    return cast(Result, call_tool(SERVER, "simulate-research-query", _args, TOOLS_HASH))
