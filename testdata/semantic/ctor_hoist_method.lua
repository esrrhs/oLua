local function f()
    local sum=0
    for i=1,1 do
        local record={x=2,y=3}
        sum=sum+record.x+record.y
        record:missing()
    end
    return sum
end
return f()
