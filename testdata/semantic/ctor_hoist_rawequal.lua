local function f()
    local prev
    local same=0
    local sum=0
    for i=1,3 do
        local record={x=2,y=3}
        if prev and rawequal(prev,record) then
            same=same+1
        end
        prev=record
        sum=sum+record.x+record.y
    end
    return sum,same
end
return f()
